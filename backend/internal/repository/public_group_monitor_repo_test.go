//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPublicGroupMonitorBatchSaveIsAtomic(t *testing.T) {
	configs := []service.PublicGroupMonitorConfig{{GroupID: 1, Enabled: true, IdleMinutes: 60}, {GroupID: 2, IdleMinutes: 60, QuizModel: "test-model", QuizPlatform: "openai"}}
	for _, tc := range []struct {
		name string
		rows int64
	}{{"all groups saved", 2}, {"one group became ineligible", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectExec(`(?s)INSERT INTO public_group_monitor_config .*jsonb_to_recordset.*quiz_model=EXCLUDED.quiz_model`).WithArgs(sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, tc.rows))
			if tc.rows == 2 {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			err = (&channelMonitorV2Repository{db: db}).SavePublicGroupMonitorConfigs(context.Background(), configs)
			if tc.rows == 2 {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, service.ErrPublicGroupMonitorConfig)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestReadPublicGroupQuizDetailIncludesAccountAndAnswer(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	checkedAt := time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
	mock.ExpectQuery(`SELECT p\.group_id,p\.source,p\.status,p\.latency_ms,p\.checked_at,p\.model,p\.platform,p\.account_id,p\.account_name,p\.result_text`).
		WithArgs(int64(9), "quiz", checkedAt).
		WillReturnRows(sqlmock.NewRows([]string{"group_id", "source", "status", "latency_ms", "checked_at", "model", "platform", "account_id", "account_name", "result_text", "probe_message", "attempts"}).
			AddRow(int64(9), "quiz", "operational", int64(420), checkedAt, "reasoner", "openai", int64(123), "account-a", "21", "", `[]`))

	detail, err := (&channelMonitorV2Repository{db: db}).ReadPublicGroupMonitorDetail(context.Background(), 9, "quiz", checkedAt, nil)
	require.NoError(t, err)
	require.Equal(t, "quiz", detail.Point.Source)
	require.Equal(t, int64(123), detail.Point.AccountID)
	require.Equal(t, "account-a", detail.Point.AccountName)
	require.Equal(t, "21", detail.Point.ResultText)
	require.True(t, detail.CorrectAnswer)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestReadPublicGroupTrafficDetailIncludesBothFirstPacketTimings(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	checkedAt := time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
	mock.ExpectQuery(`SELECT p\.group_id,p\.source,p\.status,p\.latency_ms,p\.checked_at,p\.model,p\.platform,p\.account_id,p\.account_name,p\.result_text`).
		WithArgs(int64(9), "traffic", checkedAt).
		WillReturnRows(sqlmock.NewRows([]string{"group_id", "source", "status", "latency_ms", "checked_at", "model", "platform", "account_id", "account_name", "result_text", "probe_message", "attempts"}).
			AddRow(int64(9), "traffic", "operational", int64(120), checkedAt, "model-a", "openai", nil, "", "", "", `[]`))
	mock.ExpectQuery(`(?s)WITH targets.*selected AS MATERIALIZED.*LEFT JOIN LATERAL.*log.request_id=nullif`).WithArgs(checkedAt.Add(-time.Minute), checkedAt, "{9}", `{"model-a"}`).
		WillReturnRows(sqlmock.NewRows([]string{"created_at", "status", "model", "account_name", "account_id", "first_packet_ms", "first_token_ms", "client_first_packet_ms", "code", "upstream_code", "phase", "message", "upstream_message", "attempts"}).
			AddRow(checkedAt.Add(-30*time.Second), "operational", "model-a", "龙元", int64(123), int64(120), int64(100), int64(80), 0, 0, "", "", "", `[{"account_id":456,"account_name":"派大星","upstream_status_code":429,"message":"rate limited"}]`).
			AddRow(checkedAt.Add(-31*time.Second), "error", "model-a", "", nil, nil, nil, nil, 503, 429, "routing", "request failed", "upstream quota exhausted", `[{"account_id":456,"account_name":"派大星","upstream_status_code":429,"message":"quota exhausted; token=example-secret"}]`))

	detail, err := (&channelMonitorV2Repository{db: db}).ReadPublicGroupMonitorDetail(context.Background(), 9, "traffic", checkedAt, []string{"model-a"})
	require.NoError(t, err)
	require.Len(t, detail.Records, 2)
	require.Equal(t, "traffic", detail.Records[0].Source)
	require.Equal(t, int64(120), *detail.Records[0].FirstPacketMs)
	require.Equal(t, int64(100), *detail.Records[0].FirstTokenMs)
	require.Equal(t, int64(80), *detail.Records[0].ClientFirstPacketMs)
	require.Equal(t, "派大星", detail.Records[0].Attempts[0].AccountName)
	require.Equal(t, "HTTP 503 · HTTP 429 · upstream quota exhausted · request failed", detail.Records[1].Message)
	require.Equal(t, "routing", detail.Records[1].Phase)
	require.Equal(t, "派大星", detail.Records[1].Attempts[0].AccountName)
	require.NotContains(t, detail.Records[1].Attempts[0].Message, "example-secret")
	require.Zero(t, detail.Records[1].AccountID)
	require.NoError(t, mock.ExpectationsWereMet())
}
