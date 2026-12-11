//go:build unit

package repository

import (
	"context"
	"testing"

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
