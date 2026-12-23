//go:build unit

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountSchedulingErrorEmailQueuesImmediatelyForConfiguredRecipient(t *testing.T) {
	outbox := &balanceCenterAlertOutboxStub{}
	notifier := &AccountSchedulingErrorNotifier{
		settings: NewBalanceCenterService(nil, &balanceCenterSettingRepoStub{values: map[string]string{
			SettingKeyBalanceCenterEmailRecipient: "alerts@example.com",
		}}),
		outbox: outbox,
	}
	now := time.Now().UTC()
	for i := 0; i < 2; i++ {
		require.NoError(t, notifier.Notify(context.Background(), 7, "枫叶", "upstream timeout", now))
	}
	require.Len(t, outbox.inputs, 2)
	require.Equal(t, outbox.inputs[0].SourceKey, outbox.inputs[1].SourceKey)
	require.Equal(t, now, outbox.inputs[0].AvailableAt)
	require.Equal(t, "alerts@example.com", outbox.inputs[0].Recipient)
	require.Equal(t, AlertEmailSourceAccountSchedulingError, outbox.inputs[0].SourceType)
}

func TestAccountErrorRecoveryDelayClassification(t *testing.T) {
	for _, reason := range []string{openAIUpstreamInsufficientBalanceMessage, "Stream data interval timeout (repeated failures) for model: test", "Custom error code 503: upstream unavailable"} {
		require.Equal(t, 5*time.Minute, AccountErrorRecoveryDelay(reason), reason)
	}
	for _, reason := range []string{"Authentication failed (401): invalid key", "Access forbidden (403): insufficient balance", "Custom error code 403: disabled", "Workspace deactivated (402)", "Custom error code 5000: invalid"} {
		require.Zero(t, AccountErrorRecoveryDelay(reason), reason)
	}
}

func TestAccountSchedulingErrorBillingReasons(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{"error":{"code":"insufficient_quota"}}`, "配额"},
		{`{"response":{"error":{"code":"billing_hard_limit_reached"}}}`, "计费上限"},
		{"额度不足", "配额"},
		{`{"error":{"code":"insufficient_quota","message":"Insufficient account balance"}}`, "上游返回余额不足"},
	} {
		repo := &teamLinkedAccountRepoStub{teamAccounts: newTeamLinkedFixture()}
		rl, _ := newTeamLinkedTestService(repo)
		account := newTeamLinkedAccount(1, "team-A")
		require.True(t, rl.HandleUpstreamError(context.Background(), &account, 429, nil, []byte(tc.input)))
		account.Status, account.ErrorMessage = StatusError, repo.setErrorMsgs[account.ID]
		require.True(t, isOpenAIUpstreamBalanceStopped(&account))
		require.Equal(t, 5*time.Minute, AccountErrorRecoveryDelay(account.ErrorMessage))
		_, body := buildAccountSchedulingErrorEmail(1, "测试", account.ErrorMessage, time.Now())
		require.Contains(t, body, tc.want)
		require.NotContains(t, body, "请充值")
		if tc.want != "上游返回余额不足" {
			require.NotContains(t, body, "余额不足")
		}
	}
}

func TestAccountErrorRecoveryRequiresFreshPositiveBalance(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Minute)
	amount := 45.76
	snapshot := &UpstreamBillingProbeSnapshot{LastAttemptAt: now, Balance: &UpstreamAccountBalanceSnapshot{Status: UpstreamBillingProbeStatusOK, Amount: &amount, ReceivedAt: &now}}
	require.True(t, CanRecoverAccountFromBillingProbe(snapshot))
	snapshot.Balance.ReceivedAt = &old
	require.False(t, CanRecoverAccountFromBillingProbe(snapshot))
	snapshot.Balance.ReceivedAt = &now
	for _, v := range []float64{0, -1, math.Inf(1), math.NaN()} {
		amount = v
		require.False(t, CanRecoverAccountFromBillingProbe(snapshot))
	}
	amount = 45.76
	for _, status := range []int{401, 402, 403, 429} {
		snapshot.HTTPStatus = status
		require.False(t, CanRecoverAccountFromBillingProbe(snapshot))
	}
}

func TestAccountSchedulingErrorEmailRedactsAndEscapes(t *testing.T) {
	subject, body := buildAccountSchedulingErrorEmail(7, "枫叶\nBcc: unwanted", `Authentication failed (401): <script>api_key=TEST_SECRET</script>`, time.Date(2026, 12, 4, 4, 3, 0, 0, time.UTC))
	require.NotContains(t, subject, "\n")
	require.Contains(t, body, "枫叶")
	require.Contains(t, body, "ID：7")
	require.Contains(t, body, "Authentication failed (401)")
	require.Contains(t, body, "12:03:00")
	require.NotContains(t, body, "<script>")
	require.NotContains(t, body, "TEST_SECRET")
	_, body = buildAccountSchedulingErrorEmail(7, "枫叶", `Authentication failed (401): rejected api_key=TEST_SECRET`, time.Now())
	require.Contains(t, body, "rejected")
	require.NotContains(t, body, "TEST_SECRET")
	_, body = buildAccountSchedulingErrorEmail(7, "枫叶", `Access forbidden (403): {"error":"raw data", "headers": {"x-test":"header-secret"}}`, time.Now())
	require.Contains(t, body, "Access forbidden (403)")
	require.NotContains(t, body, "raw data")
	require.NotContains(t, body, "header-secret")
}
