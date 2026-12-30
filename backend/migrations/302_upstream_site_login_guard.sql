-- 先持久占位再请求，进程异常退出也不能自动重试。空值表示允许登录。
ALTER TABLE upstream_site_credentials ADD COLUMN IF NOT EXISTS login_guard TEXT NOT NULL DEFAULT '';
ALTER TABLE upstream_site_credentials ADD COLUMN IF NOT EXISTS login_failure TEXT NOT NULL DEFAULT '';

-- 此站点要求浏览器安全验证，已知不支持后台密码登录，升级时不再试登。
WITH blocked AS (
    UPDATE upstream_site_credentials SET login_guard = 'paused'
    WHERE lower(rtrim(host, '.')) = 'sub2api.zquant.site' AND login_guard = ''
    RETURNING host
)
INSERT INTO announcements(title,content,status,notify_mode,targeting)
SELECT '渠道监控告警：ZQuant 自动网页登录已停用',
       '该上游要求浏览器安全验证。已停用后台密码登录，保留已保存的凭据及 API Key 余额、倍率查询。请在上游官网人工核实安全状态。',
       'active','silent','{"admin_only":true,"public_on_home":false,"any_of":[{}]}'::jsonb
FROM blocked;
