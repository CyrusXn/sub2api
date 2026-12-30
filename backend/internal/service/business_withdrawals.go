package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
)

const (
	merchantLoginURL                = "https://www.anzhiyu.com/api/v1/auth/login"
	merchantWithdrawalURL           = "https://www.anzhiyu.com/api/v1/merchant/withdrawals"
	merchantWithdrawalReferer       = "https://www.anzhiyu.com/merchant/withdrawals"
	merchantLoginReferer            = "https://www.anzhiyu.com/login"
	withdrawalSyncKey               = "business_merchant_withdrawal_last_sync"
	withdrawalStatusKey             = "business_merchant_withdrawal_sync_status"
	withdrawalCredentialsEnv        = "BUSINESS_MERCHANT_WITHDRAWAL_CREDENTIALS_FILE"
	expectedMerchantID        int64 = 26
)

var (
	withdrawalAmountPattern = regexp.MustCompile(`^[0-9]{1,14}(\.[0-9]{1,6})?$`)
	errWithdrawalAuth       = errors.New("提现接口拒绝认证或没有访问权限")
	errWithdrawalConfig     = errors.New("提现凭据文件不可用或格式无效")
)

type BusinessWithdrawal struct {
	ID         int64     `json:"id"`
	OccurredAt time.Time `json:"created_at"`
	Amount     string    `json:"amount"`
}

type withdrawalCredentials struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	Token     string `json:"-"`
	Session   string `json:"-"`
	UserAgent string `json:"user_agent"`
}

func loginBusinessWithdrawals(ctx context.Context, client *http.Client, endpoint string, creds withdrawalCredentials) (withdrawalCredentials, error) {
	if strings.TrimSpace(creds.Email) == "" || creds.Password == "" {
		return withdrawalCredentials{}, errWithdrawalConfig
	}
	body, err := json.Marshal(struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}{Email: creds.Email, Password: creds.Password})
	if err != nil {
		return withdrawalCredentials{}, errWithdrawalConfig
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return withdrawalCredentials{}, errors.New("登录接口地址无效")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "zh")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Referer", merchantLoginReferer)
	if creds.UserAgent != "" {
		req.Header.Set("User-Agent", creds.UserAgent)
	}
	res, err := client.Do(req)
	if err != nil {
		return withdrawalCredentials{}, errors.New("登录请求失败")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return withdrawalCredentials{}, fmt.Errorf("%w（HTTP %d）", errWithdrawalAuth, res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return withdrawalCredentials{}, fmt.Errorf("登录接口返回 HTTP %d", res.StatusCode)
	}
	var payload struct {
		Code        *int   `json:"code"`
		AccessToken string `json:"access_token"`
		Requires2FA bool   `json:"requires_2fa"`
		Data        *struct {
			AccessToken string `json:"access_token"`
			Requires2FA bool   `json:"requires_2fa"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&payload); err != nil {
		return withdrawalCredentials{}, errors.New("登录接口未返回有效数据")
	}
	if payload.Code != nil && *payload.Code != 0 {
		if *payload.Code == http.StatusUnauthorized || *payload.Code == http.StatusForbidden {
			return withdrawalCredentials{}, errWithdrawalAuth
		}
		return withdrawalCredentials{}, errors.New("登录接口拒绝登录")
	}
	if payload.Requires2FA || (payload.Data != nil && payload.Data.Requires2FA) {
		return withdrawalCredentials{}, fmt.Errorf("%w：需要二次认证", errWithdrawalAuth)
	}
	token := strings.TrimSpace(payload.AccessToken)
	if payload.Data != nil {
		token = strings.TrimSpace(payload.Data.AccessToken)
	}
	if token == "" {
		return withdrawalCredentials{}, errWithdrawalAuth
	}
	creds.Token = token
	creds.Session = ""
	for _, cookie := range res.Cookies() {
		if cookie.Name == "server_session_66e4c026" {
			creds.Session = cookie.Value
			break
		}
	}
	return creds, nil
}

func fetchBusinessWithdrawals(ctx context.Context, client *http.Client, endpoint string, creds withdrawalCredentials) ([]BusinessWithdrawal, error) {
	var entries []BusinessWithdrawal
	for page := 1; page <= 100; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?page=%d&page_size=20&timezone=Asia%%2FShanghai", endpoint, page), nil)
		if err != nil {
			return nil, errors.New("提现接口地址无效")
		}
		req.Header.Set("Authorization", "Bearer "+creds.Token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Language", "zh")
		req.Header.Set("Referer", merchantWithdrawalReferer)
		// 浏览器会话可能绑定客户端标识，沿用授权时的 User-Agent。
		if creds.UserAgent != "" {
			req.Header.Set("User-Agent", creds.UserAgent)
		}
		if creds.Session != "" {
			req.AddCookie(&http.Cookie{Name: "server_session_66e4c026", Value: creds.Session})
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("提现查询请求失败")
		}
		if res.StatusCode != http.StatusOK {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden || isUpstreamLoginRedirect(res) {
				return nil, fmt.Errorf("%w（HTTP %d）", errWithdrawalAuth, res.StatusCode)
			}
			return nil, fmt.Errorf("提现接口返回 HTTP %d", res.StatusCode)
		}
		var payload struct {
			Code *int `json:"code"`
			Data *struct {
				Pages *int `json:"pages"`
				Items []struct {
					ID         int64  `json:"id"`
					MerchantID int64  `json:"merchant_id"`
					Amount     string `json:"amount"`
					CreatedAt  string `json:"created_at"`
					Status     string `json:"status"`
				} `json:"items"`
			} `json:"data"`
		}
		decoder := json.NewDecoder(io.LimitReader(res.Body, 512<<10))
		err = decoder.Decode(&payload)
		_ = res.Body.Close()
		if err == nil && payload.Code != nil && (*payload.Code == http.StatusUnauthorized || *payload.Code == http.StatusForbidden) {
			return nil, errWithdrawalAuth
		}
		if err != nil || payload.Code == nil || *payload.Code != 0 || payload.Data == nil || payload.Data.Pages == nil || *payload.Data.Pages < 0 || *payload.Data.Pages > 100 {
			return nil, errors.New("提现接口未返回有效分页数据")
		}
		for _, item := range payload.Data.Items {
			if item.MerchantID != expectedMerchantID {
				return nil, errors.New("提现记录不属于指定商户")
			}
			if item.Status != "paid" {
				continue
			}
			occurredAt, err := time.Parse(time.RFC3339Nano, item.CreatedAt)
			if item.ID <= 0 || err != nil || !withdrawalAmountPattern.MatchString(item.Amount) || strings.Trim(item.Amount, "0.") == "" {
				return nil, errors.New("已打款提现记录的编号、时间或金额无效")
			}
			entries = append(entries, BusinessWithdrawal{ID: item.ID, Amount: item.Amount, OccurredAt: occurredAt})
		}
		if page >= *payload.Data.Pages {
			return entries, nil
		}
	}
	return nil, errors.New("提现查询超过分页上限")
}

// BusinessWithdrawalStatus 只返回固定的状态值，不向页面暴露凭据、路径或上游响应。
func (s *DashboardAggregationService) BusinessWithdrawalStatus(ctx context.Context) string {
	if s == nil || s.settingRepo == nil {
		return ""
	}
	if strings.TrimSpace(os.Getenv(withdrawalCredentialsEnv)) == "" {
		return "disabled"
	}
	status, err := s.settingRepo.GetValue(ctx, withdrawalStatusKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && status == "") {
		return "pending"
	}
	if err == nil {
		switch status {
		case "ok", "auth_failed", "credentials_unavailable", "sync_failed":
			return status
		}
	}
	return "status_unavailable"
}

func (s *DashboardAggregationService) recordBusinessWithdrawalStatus(ctx context.Context, syncErr error) {
	status := "ok"
	switch {
	case errors.Is(syncErr, errWithdrawalAuth):
		status = "auth_failed"
	case errors.Is(syncErr, errWithdrawalConfig):
		status = "credentials_unavailable"
	case syncErr != nil:
		// 网络异常不能证明此前不可用的凭据已经恢复。
		previous, err := s.settingRepo.GetValue(ctx, withdrawalStatusKey)
		if err != nil && !errors.Is(err, ErrSettingNotFound) {
			logger.LegacyPrintf("service.dashboard_aggregation", "[DashboardAggregation] 无法读取鱼鱼提现同步状态")
			return
		}
		if previous == "auth_failed" || previous == "credentials_unavailable" {
			return
		}
		status = "sync_failed"
	}
	if err := s.settingRepo.Set(ctx, withdrawalStatusKey, status); err != nil {
		logger.LegacyPrintf("service.dashboard_aggregation", "[DashboardAggregation] 无法保存鱼鱼提现同步状态")
	}
}

func (s *DashboardAggregationService) scheduleBusinessWithdrawals() {
	path := strings.TrimSpace(os.Getenv(withdrawalCredentialsEnv))
	if path == "" || s.settingRepo == nil {
		return
	}
	sink, ok := s.repo.(interface {
		StoreBusinessWithdrawals(context.Context, []BusinessWithdrawal) error
	})
	if !ok {
		return
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// 启动一分钟后同步，此后每日运行；北京时间日期标记防止重启或多实例造成重复请求。
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		release, ok := tryAcquireSingletonLeaderLock(ctx, s.lockCache, s.db, "dashboard:merchant-withdrawals:leader", s.instanceID, 3*time.Minute)
		if !ok {
			return
		}
		defer release()
		now := time.Now()
		day := businessWithdrawalSyncDay(now)
		last, err := s.settingRepo.GetValue(ctx, withdrawalSyncKey)
		if !shouldSyncBusinessWithdrawals(last, now) || (err != nil && !errors.Is(err, ErrSettingNotFound)) {
			return
		}
		if err := s.settingRepo.Set(ctx, withdrawalSyncKey, day); err != nil {
			return
		}
		syncErr := s.syncBusinessWithdrawals(ctx, client, sink.StoreBusinessWithdrawals, path, merchantLoginURL, merchantWithdrawalURL)
		// 上游超时后仍有独立的时间窗口保存失败状态。
		statusCtx, cancelStatus := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelStatus()
		s.recordBusinessWithdrawalStatus(statusCtx, syncErr)
		if syncErr != nil {
			logger.LegacyPrintf("service.dashboard_aggregation", "[DashboardAggregation] 鱼鱼提现同步未完成: %v", syncErr)
		}
	}
	s.timingWheel.Schedule("dashboard:merchant-withdrawals:initial", time.Minute, run)
	s.timingWheel.ScheduleRecurring("dashboard:merchant-withdrawals", 24*time.Hour, run)
}

func (s *DashboardAggregationService) syncBusinessWithdrawals(ctx context.Context, client *http.Client, store func(context.Context, []BusinessWithdrawal) error, path, loginURL, withdrawalURL string) error {
	// 提现凭据来自独立文件，但站点未配置或已暂停时，日任务也不能绕过保护。
	if s.siteCredentials == nil {
		return errWithdrawalConfig
	}
	site, err := s.siteCredentials.GetByHost(ctx, mustUpstreamHost(merchantLoginURL))
	if err != nil || site == nil {
		return errWithdrawalConfig
	}
	if site.LoginGuard != "" {
		return errWithdrawalAuth
	}
	creds, err := readWithdrawalCredentials(path)
	if err != nil {
		return err
	}
	attempt := uuid.NewString()
	ok, err := s.siteCredentials.BeginLogin(ctx, site.Host, site.UpdatedAt, attempt)
	if err != nil || !ok {
		return errWithdrawalAuth
	}
	syncErr := syncBusinessWithdrawalsWithEndpoints(ctx, client, loginURL, withdrawalURL, store, creds)
	notice := ""
	if errors.Is(syncErr, errWithdrawalAuth) {
		// 只使用本模块定义的固定错误，不包含响应正文。
		notice = "鱼鱼提现同步认证失败：" + syncErr.Error() + "。已暂停该站点的自动网页登录。请检查商户凭据文件并完成人工验证，再到「上游站点账号」重新输入并保存凭据。"
	}
	finishCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if changed, err := s.siteCredentials.FinishLogin(finishCtx, site.Host, site.UpdatedAt, attempt, notice); err != nil || !changed {
		return errWithdrawalAuth
	}
	return syncErr
}

func readWithdrawalCredentials(path string) (withdrawalCredentials, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return withdrawalCredentials{}, errWithdrawalConfig
	}
	raw, err := os.ReadFile(path)
	var creds withdrawalCredentials
	if err != nil || json.Unmarshal(raw, &creds) != nil || strings.TrimSpace(creds.Email) == "" || creds.Password == "" {
		return withdrawalCredentials{}, errWithdrawalConfig
	}
	return creds, nil
}

func syncBusinessWithdrawalsWithEndpoints(ctx context.Context, client *http.Client, loginURL, withdrawalURL string, store func(context.Context, []BusinessWithdrawal) error, creds withdrawalCredentials) error {
	creds, err := loginBusinessWithdrawals(ctx, client, loginURL, creds)
	if err != nil {
		if errors.Is(err, errWithdrawalAuth) {
			return err
		}
		return fmt.Errorf("%w：%v", errWithdrawalAuth, err)
	}
	entries, err := fetchBusinessWithdrawals(ctx, client, withdrawalURL, creds)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		if err := store(ctx, entries); err != nil {
			return errors.New("保存提现账本失败，请核对目标账号和数据库")
		}
	}
	return nil
}

func businessWithdrawalSyncDay(now time.Time) string {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		location = time.FixedZone("CST", 8*60*60)
	}
	return now.In(location).Format("2006-01-02")
}

func shouldSyncBusinessWithdrawals(lastSyncDay string, now time.Time) bool {
	return strings.TrimSpace(lastSyncDay) != businessWithdrawalSyncDay(now)
}
