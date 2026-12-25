//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyRouteModelAudit(t *testing.T) {
	key := &APIKey{
		RouteRequestedModel: "client-model",
		RouteTargetModel:    "target-model",
		RouteReason:         "cross_model_retry",
	}
	upstream := "upstream-model"
	chain := "target-model→upstream-model"
	log := &UsageLog{
		Model:             "target-model",
		RequestedModel:    "target-model",
		UpstreamModel:     &upstream,
		ModelMappingChain: &chain,
		TotalCost:         0.42,
		ActualCost:        0.17,
	}

	applyRouteModelAudit(log, key)

	require.Equal(t, "client-model", log.RequestedModel)
	require.Equal(t, "target-model", log.Model)
	require.Equal(t, &upstream, log.UpstreamModel)
	require.Equal(t, "client-model→target-model→upstream-model [cross_model_retry]", optionalStringValue(log.ModelMappingChain))
	require.Equal(t, 0.42, log.TotalCost)
	require.Equal(t, 0.17, log.ActualCost)
}

func TestApplyRouteModelAuditWithoutExistingMapping(t *testing.T) {
	log := &UsageLog{Model: "target-model", RequestedModel: "target-model"}
	applyRouteModelAudit(log, &APIKey{
		RouteRequestedModel: "client-model",
		RouteTargetModel:    "target-model",
		RouteReason:         "cross_model_unavailable",
	})

	require.Equal(t, "client-model", log.RequestedModel)
	require.Nil(t, log.UpstreamModel, "没有账号层映射时不改变 UpstreamModel 既有语义")
	require.Equal(t, "client-model→target-model [cross_model_unavailable]", optionalStringValue(log.ModelMappingChain))
}

func TestApplyRouteModelAuditKeepsOrdinaryUsageUnchanged(t *testing.T) {
	upstream := "upstream-model"
	chain := "requested-model→upstream-model"
	log := &UsageLog{
		Model:             "requested-model",
		RequestedModel:    "requested-model",
		UpstreamModel:     &upstream,
		ModelMappingChain: &chain,
	}

	applyRouteModelAudit(log, &APIKey{})

	require.Equal(t, "requested-model", log.RequestedModel)
	require.Equal(t, &upstream, log.UpstreamModel)
	require.Equal(t, chain, optionalStringValue(log.ModelMappingChain))
}

func TestAPIKeyRouteAuditFieldsAreNotJSONSerialized(t *testing.T) {
	key := &APIKey{
		RouteRequestedModel: "client-model",
		RouteTargetModel:    "target-model",
		RouteReason:         "cross_model_unavailable",
	}
	raw, err := json.Marshal(key)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "RouteRequestedModel")
	require.NotContains(t, string(raw), "RouteTargetModel")
	require.NotContains(t, string(raw), "RouteReason")
}
