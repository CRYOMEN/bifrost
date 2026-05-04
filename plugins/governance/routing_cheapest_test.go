package governance

import (
	"context"
	"testing"
	"time"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/configstore"
	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/maximhq/bifrost/framework/modelcatalog"
	"github.com/maximhq/bifrost/framework/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// installFormulaForTarget registers a global, exact-match override on the
// catalog mapping (provider, model, requestType) → formula. Used to set up
// per-target pricing for the cheapest-selector tests.
func installFormulaForTarget(t *testing.T, mc *modelcatalog.ModelCatalog, id, provider, model, formula string, rt schemas.RequestType) {
	t.Helper()
	require.NoError(t, mc.UpsertPricingOverrides(&configstoreTables.TablePricingOverride{
		ID:               id,
		Name:             id,
		ScopeKind:        string(modelcatalog.ScopeKindProvider),
		ProviderID:       bifrost.Ptr(provider),
		MatchType:        string(modelcatalog.MatchTypeExact),
		Pattern:          model,
		RequestTypes:     []schemas.RequestType{rt},
		PricingPatchJSON: "{}",
		FormulaCEL:       bifrost.Ptr(formula),
	}))
}

// newCheapestEngine wires a routing engine with a model catalog suitable for
// the cheapest-strategy tests below. The store is a fresh in-memory governance
// store; the catalog has no built-in pricing data and only the overrides the
// individual tests install.
func newCheapestEngine(t *testing.T) (*RoutingEngine, *LocalGovernanceStore, *modelcatalog.ModelCatalog) {
	t.Helper()
	store, err := NewLocalGovernanceStore(context.Background(), NewMockLogger(), nil, &configstore.GovernanceConfig{}, nil)
	require.NoError(t, err)
	mc := modelcatalog.NewTestCatalog(nil)
	engine, err := NewRoutingEngine(store, NewMockLogger(), schemas.Ptr(10), mc)
	require.NoError(t, err)
	return engine, store, mc
}

// TestEvaluateRoutingRules_Cheapest_PicksLowestCost — three candidates with
// distinct per-second rates, same body; the rule with the lowest formula wins.
func TestEvaluateRoutingRules_Cheapest_PicksLowestCost(t *testing.T) {
	engine, store, mc := newCheapestEngine(t)
	rt := schemas.VideoGenerationRequest

	installFormulaForTarget(t, mc, "byteplus-direct", "byteplus_direct", "seedance-2.0", "duration_seconds * 0.10", rt)
	installFormulaForTarget(t, mc, "reseller-a", "reseller_a", "seedance-2.0", "duration_seconds * 0.20", rt)
	installFormulaForTarget(t, mc, "reseller-b", "reseller_b", "seedance-2.0", "duration_seconds * 0.15", rt)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "cheapest-rule",
		Name:              "Pick Cheapest Seedance",
		CelExpression:     "model == 'seedance-2.0'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("byteplus_direct"), Model: bifrost.Ptr("seedance-2.0")},
			{Provider: bifrost.Ptr("reseller_a"), Model: bifrost.Ptr("seedance-2.0")},
			{Provider: bifrost.Ptr("reseller_b"), Model: bifrost.Ptr("seedance-2.0")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
	decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
		Provider:    "byteplus_direct",
		Model:       "seedance-2.0",
		RequestType: string(rt),
		Body: map[string]any{
			"resolution": "720p",
			"duration":   5.0,
		},
	})

	require.NoError(t, err)
	require.NotNil(t, decision)
	assert.Equal(t, "byteplus_direct", decision.Provider, "0.10/sec is the lowest rate")
}

// TestEvaluateRoutingRules_Cheapest_FlipsByResolution — different formulas
// produce different orderings at different resolutions, so the same rule
// picks different providers per request.
func TestEvaluateRoutingRules_Cheapest_FlipsByResolution(t *testing.T) {
	engine, store, mc := newCheapestEngine(t)
	rt := schemas.VideoGenerationRequest

	// Provider A: cheap at low res, pricey at high res.
	installFormulaForTarget(t, mc, "tier-a-formula", "tier_a", "video-x",
		`(resolution == "1080p" ? 0.30 : resolution == "720p" ? 0.20 : 0.10) * duration_seconds`, rt)
	// Provider B: flat — wins at high res, loses at low res.
	installFormulaForTarget(t, mc, "tier-b-formula", "tier_b", "video-x",
		"0.18 * duration_seconds", rt)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "flip-rule",
		Name:              "Flip By Resolution",
		CelExpression:     "model == 'video-x'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("tier_a"), Model: bifrost.Ptr("video-x")},
			{Provider: bifrost.Ptr("tier_b"), Model: bifrost.Ptr("video-x")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	cases := []struct {
		resolution string
		want       string
	}{
		{"480p", "tier_a"}, // 0.10 < 0.18
		{"720p", "tier_b"}, // 0.20 > 0.18
		{"1080p", "tier_b"},
	}
	for _, tc := range cases {
		t.Run(tc.resolution, func(t *testing.T) {
			bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
			decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
				Provider:    "tier_a",
				Model:       "video-x",
				RequestType: string(rt),
				Body: map[string]any{
					"resolution": tc.resolution,
					"duration":   5.0,
				},
			})
			require.NoError(t, err)
			require.NotNil(t, decision)
			assert.Equal(t, tc.want, decision.Provider, "resolution=%s", tc.resolution)
		})
	}
}

// TestEvaluateRoutingRules_Cheapest_SkipsTargetsWithoutFormula — a target
// whose pricing has no formula is silently skipped; the cheapest of the
// remaining candidates wins.
func TestEvaluateRoutingRules_Cheapest_SkipsTargetsWithoutFormula(t *testing.T) {
	engine, store, mc := newCheapestEngine(t)
	rt := schemas.VideoGenerationRequest

	// Two targets have formulas; one (reseller_x) does not — it must be skipped.
	installFormulaForTarget(t, mc, "with-formula-a", "byteplus_direct", "video-y", "duration_seconds * 0.30", rt)
	installFormulaForTarget(t, mc, "with-formula-b", "reseller_b", "video-y", "duration_seconds * 0.18", rt)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "skip-rule",
		Name:              "Skip Unpriceable",
		CelExpression:     "model == 'video-y'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("byteplus_direct"), Model: bifrost.Ptr("video-y")},
			{Provider: bifrost.Ptr("reseller_x"), Model: bifrost.Ptr("video-y")}, // no formula
			{Provider: bifrost.Ptr("reseller_b"), Model: bifrost.Ptr("video-y")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
	decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
		Provider:    "byteplus_direct",
		Model:       "video-y",
		RequestType: string(rt),
		Body: map[string]any{
			"resolution": "720p",
			"duration":   3.0,
		},
	})

	require.NoError(t, err)
	require.NotNil(t, decision)
	assert.Equal(t, "reseller_b", decision.Provider, "0.18/sec wins; reseller_x skipped (no formula)")
}

// TestEvaluateRoutingRules_Cheapest_NoFormulasYieldsNoDecision — when every
// candidate fails estimation the rule produces no decision; downstream
// default routing applies.
func TestEvaluateRoutingRules_Cheapest_NoFormulasYieldsNoDecision(t *testing.T) {
	engine, store, _ := newCheapestEngine(t) // catalog has no overrides at all
	rt := schemas.VideoGenerationRequest

	rule := &configstoreTables.TableRoutingRule{
		ID:                "no-priceable",
		Name:              "Nothing Priceable",
		CelExpression:     "model == 'video-z'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("p1"), Model: bifrost.Ptr("video-z")},
			{Provider: bifrost.Ptr("p2"), Model: bifrost.Ptr("video-z")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
	decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
		Provider:    "p1",
		Model:       "video-z",
		RequestType: string(rt),
		Body:        map[string]any{"resolution": "720p", "duration": 2.0},
	})

	require.NoError(t, err)
	assert.Nil(t, decision)
}

// TestEvaluateRoutingRules_Cheapest_TieBreakByPriority — when two candidates
// produce the same cost, the target with the lower Priority wins.
func TestEvaluateRoutingRules_Cheapest_TieBreakByPriority(t *testing.T) {
	engine, store, mc := newCheapestEngine(t)
	rt := schemas.VideoGenerationRequest

	// Both candidates use the same flat formula → identical cost for any body.
	installFormulaForTarget(t, mc, "tie-a", "tie_a", "tie-model", "5.0", rt)
	installFormulaForTarget(t, mc, "tie-b", "tie_b", "tie-model", "5.0", rt)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "tie-rule",
		Name:              "Tie Break",
		CelExpression:     "model == 'tie-model'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("tie_a"), Model: bifrost.Ptr("tie-model"), Priority: 5},
			{Provider: bifrost.Ptr("tie_b"), Model: bifrost.Ptr("tie-model"), Priority: 1},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
	decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
		Provider:    "tie_a",
		Model:       "tie-model",
		RequestType: string(rt),
		Body:        map[string]any{},
	})

	require.NoError(t, err)
	require.NotNil(t, decision)
	assert.Equal(t, "tie_b", decision.Provider, "lower Priority wins on cost tie")
}

// TestEvaluateRoutingRules_Cheapest_NoCatalogProducesNoDecision — engine
// constructed without a model catalog cannot run cheapest selection; the
// rule yields no decision and we fall through.
func TestEvaluateRoutingRules_Cheapest_NoCatalogProducesNoDecision(t *testing.T) {
	store, err := NewLocalGovernanceStore(context.Background(), NewMockLogger(), nil, &configstore.GovernanceConfig{}, nil)
	require.NoError(t, err)
	engine, err := NewRoutingEngine(store, NewMockLogger(), schemas.Ptr(10), nil) // nil catalog
	require.NoError(t, err)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "no-catalog",
		Name:              "No Catalog Wired",
		CelExpression:     "model == 'video-w'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("p1"), Model: bifrost.Ptr("video-w")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
	decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
		Provider:    "p1",
		Model:       "video-w",
		RequestType: string(schemas.VideoGenerationRequest),
		Body:        map[string]any{},
	})

	require.NoError(t, err)
	assert.Nil(t, decision)
}

// TestEvaluateRoutingRules_Cheapest_SeedanceMultimodal — realistic Seedance
// scenario: two providers offering seedance-2.0, one priced flatly per second
// + per-reference, the other with a tiered flat-fee. Verify the body's
// reference counts shift the winner.
func TestEvaluateRoutingRules_Cheapest_SeedanceMultimodal(t *testing.T) {
	engine, store, mc := newCheapestEngine(t)
	rt := schemas.VideoGenerationRequest

	installFormulaForTarget(t, mc, "byteplus-priced", "byteplus_direct", "seedance-2.0",
		"duration_seconds * 0.15 + num_reference_images * 0.05 + num_reference_videos * 0.20",
		rt)
	installFormulaForTarget(t, mc, "reseller-flat", "reseller_a", "seedance-2.0",
		"2.50", // flat per request regardless of refs
		rt)

	rule := &configstoreTables.TableRoutingRule{
		ID:                "seedance-rule",
		Name:              "Seedance Cheapest",
		CelExpression:     "model == 'seedance-2.0'",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: bifrost.Ptr("byteplus_direct"), Model: bifrost.Ptr("seedance-2.0")},
			{Provider: bifrost.Ptr("reseller_a"), Model: bifrost.Ptr("seedance-2.0")},
		},
		Enabled: true,
		Scope:   "global",
	}
	require.NoError(t, store.UpdateRoutingRuleInMemory(context.Background(), rule))

	t.Run("short clip, no refs → byteplus per-second wins", func(t *testing.T) {
		bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
		decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
			Provider:    "byteplus_direct",
			Model:       "seedance-2.0",
			RequestType: string(rt),
			Body: map[string]any{
				"resolution": "720p",
				"duration":   5.0,
				// no content array → 0 refs
			},
		})
		require.NoError(t, err)
		require.NotNil(t, decision)
		// 5*0.15 = 0.75 < 2.50 flat
		assert.Equal(t, "byteplus_direct", decision.Provider)
	})

	t.Run("long clip with many refs → flat reseller wins", func(t *testing.T) {
		bgCtx := schemas.NewBifrostContext(context.Background(), time.Now())
		decision, err := engine.EvaluateRoutingRules(bgCtx, &RoutingContext{
			Provider:    "byteplus_direct",
			Model:       "seedance-2.0",
			RequestType: string(rt),
			Body: map[string]any{
				"resolution": "720p",
				"duration":   15.0,
				"content": []any{
					map[string]any{"type": "image_url", "role": "reference_image"},
					map[string]any{"type": "image_url", "role": "reference_image"},
					map[string]any{"type": "image_url", "role": "reference_image"},
					map[string]any{"type": "video_url", "role": "reference_video"},
					map[string]any{"type": "video_url", "role": "reference_video"},
				},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, decision)
		// byteplus: 15*0.15 + 3*0.05 + 2*0.20 = 2.25+0.15+0.40 = 2.80 > 2.50 flat
		assert.Equal(t, "reseller_a", decision.Provider)
	})
}
