package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const (
	upstreamModelCooldownInitial = 30 * time.Second
	upstreamModelCooldownRetry   = 5 * time.Minute
	upstreamModelRedisTimeout    = 200 * time.Millisecond
	upstreamModelState           = "gateway:upstream-model:{cooldown}:state"
	upstreamModelDue             = "gateway:upstream-model:{cooldown}:due"
	upstreamModelLease           = "gateway:upstream-model:{cooldown}:lease"
)

type upstreamModelFault struct {
	Group, Account                 int64
	Model, UpstreamModel, Endpoint string
	Status                         int
	Since                          int64
	Alerted                        bool
}

type upstreamModelCooldown struct {
	redis  *redis.Client
	now    func() time.Time
	probe  func(context.Context, upstreamModelFault) bool
	alert  func(context.Context, upstreamModelFault) error
	cancel context.CancelFunc
	done   chan struct{}
}

func upstreamModelRouteKey(group int64, model string) string {
	hash := sha256.Sum256([]byte(strings.TrimSpace(model)))
	return fmt.Sprintf("gateway:upstream-model:{cooldown}:route:%d:%s", group, hex.EncodeToString(hash[:]))
}
func (f upstreamModelFault) routeKey() string { return upstreamModelRouteKey(f.Group, f.Model) }
func (f upstreamModelFault) id() string       { return f.routeKey() + ":" + strconv.FormatInt(f.Account, 10) }

// 调度每轮只取一次该分组和模型的停调集合，避免按候选账号逐次访问 Redis。
type upstreamModelContextKey struct{}
type upstreamModelRouteContext struct {
	store  *upstreamModelCooldown
	group  int64
	scoped bool
	mu     sync.Mutex
	cached map[string]map[string]struct{}
}

func withUpstreamModelCooldown(ctx context.Context, store *upstreamModelCooldown) context.Context {
	if store == nil || store.redis == nil {
		return ctx
	}
	return context.WithValue(ctx, upstreamModelContextKey{}, &upstreamModelRouteContext{store: store})
}
func withUpstreamModelSelection(ctx context.Context, groupID *int64) context.Context {
	parent, _ := ctx.Value(upstreamModelContextKey{}).(*upstreamModelRouteContext)
	if parent == nil {
		return ctx
	}
	return context.WithValue(ctx, upstreamModelContextKey{}, &upstreamModelRouteContext{store: parent.store, group: derefGroupID(groupID), scoped: true, cached: make(map[string]map[string]struct{})})
}
func upstreamModelCooling(ctx context.Context, account int64, model string) bool {
	if ctx == nil || strings.TrimSpace(model) == "" {
		return false
	}
	route, _ := ctx.Value(upstreamModelContextKey{}).(*upstreamModelRouteContext)
	if route == nil {
		return false
	}
	group := route.group
	if !route.scoped {
		g, _ := ctx.Value(ctxkey.Group).(*Group)
		if g == nil {
			return false
		}
		group = g.ID
	}
	if group <= 0 {
		return false
	}
	key := upstreamModelRouteKey(group, model)
	member := strconv.FormatInt(account, 10)
	deadline, cancel := context.WithTimeout(ctx, upstreamModelRedisTimeout)
	defer cancel()
	if !route.scoped {
		cooling, err := route.store.redis.SIsMember(deadline, key, member).Result()
		return err == nil && cooling
	}
	route.mu.Lock()
	defer route.mu.Unlock()
	known, ok := route.cached[key]
	if !ok {
		known, _ = route.store.redis.SMembersMap(deadline, key).Result()
		// Redis 不可用不能把全组误停，仍保留请求内的既有切号排除列表。
		route.cached[key] = known
	}
	_, cooling := known[member]
	return cooling
}

var tripUpstreamModel = redis.NewScript(`
if redis.call('HSETNX',KEYS[1],ARGV[1],ARGV[2]) == 0 then return 0 end
redis.call('ZADD',KEYS[2],ARGV[3],ARGV[1])
redis.call('SADD',KEYS[3],ARGV[4])
return 1`)

func (s *upstreamModelCooldown) trip(ctx context.Context, f upstreamModelFault) error {
	now := s.now()
	f.Since = now.UnixNano()
	encoded, err := json.Marshal(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, upstreamModelRedisTimeout)
	defer cancel()
	return tripUpstreamModel.Run(ctx, s.redis, []string{upstreamModelState, upstreamModelDue, f.routeKey()}, f.id(), encoded, now.Add(upstreamModelCooldownInitial).UnixMilli(), f.Account).Err()
}

// 到期只改变探针资格，不从调度禁用集合移除。租约过期可交由其他进程处理，旧探针不能提交。
var claimUpstreamModel = redis.NewScript(`
local due=redis.call('ZRANGEBYSCORE',KEYS[2],'-inf',ARGV[1],'LIMIT',0,1)
if #due==0 then return {} end
local id=due[1]
local body=redis.call('HGET',KEYS[1],id)
if not body then redis.call('ZREM',KEYS[2],id); return {} end
local token=tostring(redis.call('INCR',KEYS[3]..':sequence'))
redis.call('HSET',KEYS[3],id,token)
redis.call('ZADD',KEYS[2],ARGV[2],id)
return {id,body,token}`)

var finishUpstreamModel = redis.NewScript(`
if redis.call('HGET',KEYS[3],ARGV[1]) ~= ARGV[2] then return 0 end
redis.call('HDEL',KEYS[3],ARGV[1])
if ARGV[3] == '1' then
 redis.call('HDEL',KEYS[1],ARGV[1]); redis.call('ZREM',KEYS[2],ARGV[1]); redis.call('SREM',KEYS[4],ARGV[4])
else
 redis.call('HSET',KEYS[1],ARGV[1],ARGV[5]); redis.call('ZADD',KEYS[2],ARGV[6],ARGV[1])
end
return 1`)

func (s *upstreamModelCooldown) probeNext(ctx context.Context) error {
	now := s.now()
	read, cancel := context.WithTimeout(ctx, upstreamModelRedisTimeout)
	result, err := claimUpstreamModel.Run(read, s.redis, []string{upstreamModelState, upstreamModelDue, upstreamModelLease}, now.UnixMilli(), now.Add(time.Minute).UnixMilli()).StringSlice()
	cancel()
	if err != nil || len(result) != 3 {
		return err
	}
	var f upstreamModelFault
	if err = json.Unmarshal([]byte(result[1]), &f); err != nil {
		return err
	}
	if result[0] != f.id() {
		return errors.New("上游冷却记录标识不一致")
	}
	probeCtx, stop := context.WithTimeout(ctx, 25*time.Second)
	recovered := s.probe != nil && s.probe(probeCtx, f) && probeCtx.Err() == nil
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var alertErr error
	if !recovered && !f.Alerted && s.alert != nil {
		alertCtx, stopAlert := context.WithTimeout(ctx, 5*time.Second)
		alertErr = s.alert(alertCtx, f)
		stopAlert()
		f.Alerted = alertErr == nil
	}
	next := s.now().Add(upstreamModelCooldownRetry).UnixMilli()
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	completed := "0"
	if recovered {
		completed = "1"
	}
	write, stopWrite := context.WithTimeout(ctx, upstreamModelRedisTimeout)
	defer stopWrite()
	err = finishUpstreamModel.Run(write, s.redis, []string{upstreamModelState, upstreamModelDue, upstreamModelLease, f.routeKey()}, f.id(), result[2], completed, f.Account, data, next).Err()
	return errors.Join(err, alertErr)
}

func (s *upstreamModelCooldown) start() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.probeNext(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("上游模型冷却探针或邮件入队失败")
				}
			}
		}
	}()
}

const upstreamStreamIdleTimeoutKind = "upstream_stream_idle_timeout"

func upstreamModelFaultFromEvent(ev OpsUpstreamErrorEvent) bool {
	if ev.inferredStatus || ev.Scope != string(GatewayFailureScopeAccount) || ev.Stage != string(GatewayFailureStageInference) {
		return false
	}
	switch ev.Kind {
	case "timeout":
		return ev.UpstreamStatusCode == 504 && (ev.Reason == string(responsesFirstTextTimeout) || ev.Reason == string(responsesTextIdleTimeout))
	case "first_output_timeout", upstreamStreamIdleTimeoutKind:
		return ev.UpstreamStatusCode == http.StatusGatewayTimeout
	case "http_error", "failover", "retry_exhausted", "retry_exhausted_failover", "stream_failed", openAIStreamFailedAfterOutputKind:
		return isUpstreamModelServerFault(ev.UpstreamStatusCode)
	default:
		return false
	}
}

func isUpstreamModelServerFault(status int) bool {
	return status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// 只从网关自己的上游读取计时器调用；客户端主动断开不能给账号记故障。
func recordUpstreamStreamIdleTimeout(c *gin.Context, account *Account) bool {
	if c == nil || c.Request == nil || c.Request.Context().Err() != nil || account == nil {
		return false
	}
	return appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		UpstreamStatusCode: http.StatusGatewayTimeout, Kind: upstreamStreamIdleTimeoutKind,
		Stage: string(GatewayFailureStageInference), Scope: string(GatewayFailureScopeAccount),
		Message: "Upstream stream idle timeout",
	})
}

func newUpstreamStreamIdleFailover(header http.Header) *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode: http.StatusGatewayTimeout, Stage: GatewayFailureStageInference, Scope: GatewayFailureScopeAccount,
		ResponseBody:    []byte(`{"error":{"type":"upstream_error","message":"Upstream stream idle timeout"}}`),
		ResponseHeaders: header.Clone(), SafeToFailoverAfterWrite: true,
	}
}

type upstreamModelAttempt struct {
	group, account int64
	model          string
}

const upstreamModelAttemptKey = "upstream_model_cooldown_attempt"

// 记录选号实际使用的组和模型（而非鉴权原始组），随后错误事件补上实际出站模型。
func SetUpstreamModelCooldownAttempt(c *gin.Context, groupID *int64, accountID int64, model string) {
	if c == nil {
		return
	}
	c.Set(upstreamModelAttemptKey, upstreamModelAttempt{derefGroupID(groupID), accountID, strings.TrimSpace(model)})
}

func recordUpstreamModelFault(c *gin.Context, ev OpsUpstreamErrorEvent) bool {
	if c.Request == nil || c.Request.Context().Err() != nil || !upstreamModelFaultFromEvent(ev) {
		return false
	}
	value, _ := c.Get(upstreamModelAttemptKey)
	attempt, _ := value.(upstreamModelAttempt)
	if attempt.group <= 0 || attempt.account != ev.AccountID || attempt.model == "" {
		return false
	}
	route, _ := c.Request.Context().Value(upstreamModelContextKey{}).(*upstreamModelRouteContext)
	if route == nil {
		return false
	}
	model := strings.TrimSpace(c.GetString(OpsUpstreamModelKey))
	endpoint := GetOpsUpstreamEndpoint(c)
	if endpoint == "" {
		endpoint = GetActualOpenAIUpstreamEndpoint(c)
	}
	if model == "" || upstreamTextProbeProtocol(endpoint) == "" {
		return false
	}
	f := upstreamModelFault{Group: attempt.group, Account: attempt.account, Model: attempt.model, UpstreamModel: model, Endpoint: endpoint, Status: ev.UpstreamStatusCode}
	if err := route.store.trip(c.Request.Context(), f); err != nil && c.Request.Context().Err() == nil {
		slog.Warn("写入上游模型冷却失败", "group_id", f.Group, "account_id", f.Account)
	}
	// 已识别具体组合，即使 Redis 暂不可用，也不能把它升级成整号停调。
	return true
}

func (s *OpsService) UpstreamModelCooldownContext(ctx context.Context) context.Context {
	if s == nil {
		return ctx
	}
	return withUpstreamModelCooldown(ctx, s.upstreamModelCooldown)
}

func (s *OpsService) StopUpstreamModelCooldown() {
	if s != nil && s.upstreamModelCooldown != nil && s.upstreamModelCooldown.cancel != nil {
		s.upstreamModelCooldown.cancel()
		<-s.upstreamModelCooldown.done
	}
}
