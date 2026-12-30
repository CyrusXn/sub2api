package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const upstreamSiteAccountsQuery = `
SELECT id, name, credentials->>'base_url', upstream_recharge_scale, status, type,
       COALESCE(credentials->>'api_key', '') <> '' AS has_api_key
FROM accounts
WHERE ($1 OR deleted_at IS NULL)
  AND COALESCE(credentials->>'base_url', '') <> ''
ORDER BY id`

const upstreamSiteCredentialsQuery = `
SELECT host, display_name, login_username, password_encrypted, login_guard <> '', login_failure
FROM upstream_site_credentials
ORDER BY host`

const upstreamSiteCredentialGetQuery = `
SELECT host, display_name, login_username, password_encrypted, created_at, updated_at, login_guard
FROM upstream_site_credentials
WHERE host = $1`

const upstreamSiteCredentialUpsertQuery = `
INSERT INTO upstream_site_credentials (host, display_name, login_username, password_encrypted)
VALUES ($1, $2, $3, $4)
ON CONFLICT (host) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    login_username = EXCLUDED.login_username,
    password_encrypted = CASE WHEN $5 THEN EXCLUDED.password_encrypted ELSE upstream_site_credentials.password_encrypted END,
    login_guard = CASE WHEN $5 THEN '' ELSE upstream_site_credentials.login_guard END,
    login_failure = CASE WHEN $5 THEN '' ELSE upstream_site_credentials.login_failure END,
    updated_at = CASE WHEN $5 OR upstream_site_credentials.login_username <> EXCLUDED.login_username THEN NOW() ELSE upstream_site_credentials.updated_at END`

const upstreamSiteCredentialDeleteQuery = `DELETE FROM upstream_site_credentials WHERE host = $1`

type upstreamSiteCredentialRepository struct {
	db *sql.DB
}

func NewUpstreamSiteCredentialRepository(db *sql.DB) service.UpstreamSiteCredentialRepository {
	return &upstreamSiteCredentialRepository{db: db}
}

func (r *upstreamSiteCredentialRepository) ListSites(ctx context.Context, includeHistory bool) ([]service.UpstreamSiteCredentialSummary, error) {
	// 使用记录需要保留软删除账号的归属；管理列表仍只显示现存账号。
	rows, err := r.db.QueryContext(ctx, upstreamSiteAccountsQuery, includeHistory)
	if err != nil {
		return nil, fmt.Errorf("list upstream site accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	sitesByHost := make(map[string]*service.UpstreamSiteCredentialSummary)
	preferredAccounts := make(map[string]bool)
	for rows.Next() {
		var id int64
		var name, baseURL, status, accountType string
		var scale float64
		var hasAPIKey bool
		if err := rows.Scan(&id, &name, &baseURL, &scale, &status, &accountType, &hasAPIKey); err != nil {
			return nil, fmt.Errorf("scan upstream site account: %w", err)
		}
		host, websiteURL, ok := repositoryNormalizeUpstreamSite(baseURL)
		if !ok {
			continue
		}
		site := sitesByHost[host]
		account := &service.Account{UpstreamRechargeScale: scale, Status: status, Type: accountType}
		if site == nil {
			protocol := "innom"
			if host == "api.aigclink.xyz" {
				protocol = "newapi"
			}
			site = &service.UpstreamSiteCredentialSummary{
				Host:                    host,
				WebsiteURL:              websiteURL,
				Protocol:                protocol,
				RechargeConversionScale: account.UpstreamRechargeConversionScale(),
			}
			sitesByHost[host] = site
		}
		// 与钱包探测选用账号的顺序一致，避免同站点多个账号的系数被后续账号覆盖。
		if !preferredAccounts[host] && account.IsActive() && account.Type == service.AccountTypeAPIKey && hasAPIKey {
			site.RechargeConversionScale = account.UpstreamRechargeConversionScale()
			preferredAccounts[host] = true
		}
		site.AccountIDs = append(site.AccountIDs, id)
		site.AccountNames = append(site.AccountNames, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate upstream site accounts: %w", err)
	}

	credentialRows, err := r.db.QueryContext(ctx, upstreamSiteCredentialsQuery)
	if err != nil {
		return nil, fmt.Errorf("list upstream site credentials: %w", err)
	}
	defer func() { _ = credentialRows.Close() }()
	for credentialRows.Next() {
		var host, displayName, username, ciphertext, failure string
		var paused bool
		if err := credentialRows.Scan(&host, &displayName, &username, &ciphertext, &paused, &failure); err != nil {
			return nil, fmt.Errorf("scan upstream site credential: %w", err)
		}
		if site := sitesByHost[strings.ToLower(strings.TrimSpace(host))]; site != nil {
			site.DisplayName = displayName
			site.LoginPaused = paused
			site.LoginFailure = failure
			site.LoginUsername = username
			site.HasPassword = strings.TrimSpace(ciphertext) != ""
		}
	}
	if err := credentialRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate upstream site credentials: %w", err)
	}

	sites := make([]service.UpstreamSiteCredentialSummary, 0, len(sitesByHost))
	for _, site := range sitesByHost {
		sites = append(sites, *site)
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].Host < sites[j].Host })
	return sites, nil
}

func (r *upstreamSiteCredentialRepository) GetByHost(ctx context.Context, host string) (*service.UpstreamSiteCredential, error) {
	credential := &service.UpstreamSiteCredential{}
	err := r.db.QueryRowContext(ctx, upstreamSiteCredentialGetQuery, host).Scan(
		&credential.Host,
		&credential.DisplayName,
		&credential.LoginUsername,
		&credential.PasswordCiphertext,
		&credential.CreatedAt,
		&credential.UpdatedAt,
		&credential.LoginGuard,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get upstream site credential: %w", err)
	}
	return credential, nil
}

func (r *upstreamSiteCredentialRepository) Upsert(ctx context.Context, credential *service.UpstreamSiteCredential) error {
	if credential == nil {
		return service.ErrUpstreamSiteCredentialInvalid
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upstream site credential upsert: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	_, err = tx.ExecContext(
		ctx,
		upstreamSiteCredentialUpsertQuery,
		credential.Host,
		credential.DisplayName,
		credential.LoginUsername,
		credential.PasswordCiphertext,
		credential.ResetLogin,
	)
	if err != nil {
		return fmt.Errorf("upsert upstream site credential: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE balance_center_sites SET display_name=$1, updated_at=NOW() WHERE normalized_domain=$2`, credential.DisplayName, credential.Host); err != nil {
		return fmt.Errorf("sync balance center site display name: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit upstream site credential upsert: %w", err)
	}
	return nil
}

func (r *upstreamSiteCredentialRepository) Delete(ctx context.Context, host string) error {
	if _, err := r.db.ExecContext(ctx, upstreamSiteCredentialDeleteQuery, host); err != nil {
		return fmt.Errorf("delete upstream site credential: %w", err)
	}
	return nil
}

func repositoryNormalizeUpstreamSite(rawURL string) (string, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", false
	}
	host := strings.TrimRight(strings.ToLower(parsed.Hostname()), ".")
	websiteURL := strings.ToLower(parsed.Scheme) + "://" + host
	if port := parsed.Port(); port != "" {
		websiteURL += ":" + port
	}
	return host, websiteURL, true
}

// 对同一站点原子领取唯一登录机会；数据库不可用时不允许向上游发请求。
func (r *upstreamSiteCredentialRepository) BeginLogin(ctx context.Context, host string, version time.Time, attempt string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE upstream_site_credentials SET login_guard=$3 WHERE host=$1 AND updated_at=$2 AND login_guard=''`, host, version, attempt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

const finishUpstreamLoginSQL = `WITH changed AS (
 UPDATE upstream_site_credentials SET login_guard=CASE WHEN $4='' THEN '' ELSE 'paused' END, login_failure=$4
 WHERE host=$1 AND updated_at=$2 AND (login_guard=$3 OR ($3='' AND $4<>'' AND login_guard<>'paused')) RETURNING host
), notice AS (
 INSERT INTO announcements(title,content,status,notify_mode,targeting,ends_at)
 SELECT left('` + service.MonitorAlertAnnouncementTitlePrefix + `上游网页登录已暂停：'||host,200),$4,'active','silent',
 '{"admin_only":true,"public_on_home":false,"any_of":[{}]}'::jsonb,now()+interval '7 days' FROM changed WHERE $4<>''
) SELECT EXISTS(SELECT 1 FROM changed)`

// 仅领取者能完成登录；失败时暂停和管理员通知同时提交。旧请求不能覆盖新凭据。
func (r *upstreamSiteCredentialRepository) FinishLogin(ctx context.Context, host string, version time.Time, attempt, notice string) (bool, error) {
	var changed bool
	err := r.db.QueryRowContext(ctx, finishUpstreamLoginSQL, host, version, attempt, notice).Scan(&changed)
	return changed, err
}
