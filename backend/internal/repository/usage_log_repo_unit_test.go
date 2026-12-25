//go:build unit

package repository

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPrepareUsageLogInsertPreservesRouteAuditFields(t *testing.T) {
	upstream := "upstream-model"
	chain := "client-model→target-model→upstream-model [cross_model_retry]"
	prepared := prepareUsageLogInsert(&service.UsageLog{
		Model:             "target-model",
		RequestedModel:    "client-model",
		UpstreamModel:     &upstream,
		ModelMappingChain: &chain,
	})

	require.Equal(t, "target-model", prepared.args[4])
	requested, ok := prepared.args[5].(sql.NullString)
	require.True(t, ok)
	require.True(t, requested.Valid)
	require.Equal(t, "client-model", requested.String)
	upstreamArg, ok := prepared.args[6].(sql.NullString)
	require.True(t, ok)
	require.Equal(t, upstream, upstreamArg.String)

	columns := strings.Split(usageLogSelectColumns, ", ")
	chainIndex := -1
	for i, column := range columns {
		if column == "model_mapping_chain" {
			chainIndex = i - 1 // SELECT has id; INSERT args do not.
			break
		}
	}
	require.GreaterOrEqual(t, chainIndex, 0)
	chainArg, ok := prepared.args[chainIndex].(sql.NullString)
	require.True(t, ok)
	require.Equal(t, chain, chainArg.String)
}

func TestSafeDateFormat(t *testing.T) {
	tests := []struct {
		name        string
		granularity string
		expected    string
	}{
		// 合法值
		{"hour", "hour", "YYYY-MM-DD HH24:00"},
		{"day", "day", "YYYY-MM-DD"},
		{"week", "week", "IYYY-IW"},
		{"month", "month", "YYYY-MM"},

		// 非法值回退到默认
		{"空字符串", "", "YYYY-MM-DD"},
		{"未知粒度 year", "year", "YYYY-MM-DD"},
		{"未知粒度 minute", "minute", "YYYY-MM-DD"},

		// 恶意字符串
		{"SQL 注入尝试", "'; DROP TABLE users; --", "YYYY-MM-DD"},
		{"带引号", "day'", "YYYY-MM-DD"},
		{"带括号", "day)", "YYYY-MM-DD"},
		{"Unicode", "日", "YYYY-MM-DD"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := safeDateFormat(tc.granularity)
			require.Equal(t, tc.expected, got, "safeDateFormat(%q)", tc.granularity)
		})
	}
}

func TestBuildUsageLogBatchInsertQuery_UsesConflictDoNothing(t *testing.T) {
	log := &service.UsageLog{
		UserID:       1,
		APIKeyID:     2,
		AccountID:    3,
		RequestID:    "req-batch-no-update",
		Model:        "gpt-5",
		InputTokens:  10,
		OutputTokens: 5,
		TotalCost:    1.2,
		ActualCost:   1.2,
		CreatedAt:    time.Now().UTC(),
	}
	prepared := prepareUsageLogInsert(log)

	query, _ := buildUsageLogBatchInsertQuery([]string{usageLogBatchKey(log.RequestID, log.APIKeyID)}, map[string]usageLogInsertPrepared{
		usageLogBatchKey(log.RequestID, log.APIKeyID): prepared,
	})

	require.Contains(t, query, "ON CONFLICT (request_id, api_key_id) DO NOTHING")
	require.NotContains(t, strings.ToUpper(query), "DO UPDATE")
}
