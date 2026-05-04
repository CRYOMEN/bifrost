package handlers

import (
	"testing"

	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/maximhq/bifrost/framework/routing"
	"github.com/stretchr/testify/assert"
)

// TestNormalizeRoutingRuleResponse_CheapestZeroesWeights verifies that the
// API response normalizer clears every target's weight when the rule's
// strategy is cheapest. Persistence-layer defaults (GORM's default:1) leak
// into the response otherwise and confuse API consumers who explicitly sent
// weight=0.
func TestNormalizeRoutingRuleResponse_CheapestZeroesWeights(t *testing.T) {
	provider := "byteplus_direct"
	model := "seedance-2.0"
	rule := &configstoreTables.TableRoutingRule{
		ID:                "rule-1",
		Name:              "test cheapest",
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: &provider, Model: &model, Weight: 1, Priority: 0},
			{Provider: &provider, Model: &model, Weight: 1, Priority: 1},
		},
	}

	normalizeRoutingRuleResponse(rule)

	for i, tgt := range rule.Targets {
		assert.Equal(t, 0.0, tgt.Weight, "target %d weight must be zeroed under cheapest strategy", i)
	}
}

// TestNormalizeRoutingRuleResponse_WeightedPreservesWeights checks that the
// normalizer leaves weights alone when the strategy actually uses them.
// Without this guard the legacy weighted-random path would lose its
// configured weights on every API response.
func TestNormalizeRoutingRuleResponse_WeightedPreservesWeights(t *testing.T) {
	provider := "openai"
	model := "gpt-4o"
	rule := &configstoreTables.TableRoutingRule{
		ID:                "rule-2",
		Name:              "test weighted",
		SelectionStrategy: routing.SelectionStrategyWeighted,
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: &provider, Model: &model, Weight: 0.7},
			{Provider: &provider, Model: &model, Weight: 0.3},
		},
	}

	normalizeRoutingRuleResponse(rule)

	assert.Equal(t, 0.7, rule.Targets[0].Weight)
	assert.Equal(t, 0.3, rule.Targets[1].Weight)
}

// TestNormalizeRoutingRuleResponse_EmptyStrategyTreatedAsWeighted ensures the
// normalizer is conservative with legacy rows: anything that is not exactly
// "cheapest" keeps its weights intact, including the empty-string default
// that older databases may carry before the selection_strategy migration.
func TestNormalizeRoutingRuleResponse_EmptyStrategyTreatedAsWeighted(t *testing.T) {
	provider := "openai"
	rule := &configstoreTables.TableRoutingRule{
		ID:                "rule-3",
		SelectionStrategy: "",
		Targets: []configstoreTables.TableRoutingTarget{
			{Provider: &provider, Weight: 0.5},
			{Provider: &provider, Weight: 0.5},
		},
	}

	normalizeRoutingRuleResponse(rule)

	assert.Equal(t, 0.5, rule.Targets[0].Weight)
	assert.Equal(t, 0.5, rule.Targets[1].Weight)
}

// TestNormalizeRoutingRuleResponse_NilRuleIsSafe guards the entry point
// against nil dereferences. List handlers iterate slices and may pass empty
// rule pointers; the helper must be safe in those cases.
func TestNormalizeRoutingRuleResponse_NilRuleIsSafe(t *testing.T) {
	normalizeRoutingRuleResponse(nil) // must not panic
}

// TestNormalizeRoutingRulesResponse_AppliesPerRule confirms the slice helper
// fans the per-rule normalization out to a mixed-strategy list, leaving the
// weighted entries untouched and zeroing only the cheapest ones.
func TestNormalizeRoutingRulesResponse_AppliesPerRule(t *testing.T) {
	provider := "openai"
	rules := []configstoreTables.TableRoutingRule{
		{
			ID:                "weighted",
			SelectionStrategy: routing.SelectionStrategyWeighted,
			Targets: []configstoreTables.TableRoutingTarget{
				{Provider: &provider, Weight: 1.0},
			},
		},
		{
			ID:                "cheapest",
			SelectionStrategy: routing.SelectionStrategyCheapest,
			Targets: []configstoreTables.TableRoutingTarget{
				{Provider: &provider, Weight: 1.0, Priority: 0},
				{Provider: &provider, Weight: 1.0, Priority: 1},
			},
		},
	}

	normalizeRoutingRulesResponse(rules)

	assert.Equal(t, 1.0, rules[0].Targets[0].Weight, "weighted rule must keep its weight")
	for i, tgt := range rules[1].Targets {
		assert.Equal(t, 0.0, tgt.Weight, "cheapest rule target %d must be zeroed", i)
	}
}

// TestNormalizeRoutingRuleResponse_DoesNotMutateOriginalSlice verifies the
// helper makes a fresh copy of the targets slice rather than mutating shared
// state. List handlers may share underlying arrays with cached governance
// data; aliasing would corrupt the in-memory store.
func TestNormalizeRoutingRuleResponse_DoesNotMutateOriginalSlice(t *testing.T) {
	provider := "byteplus"
	original := []configstoreTables.TableRoutingTarget{
		{Provider: &provider, Weight: 1.0, Priority: 0},
		{Provider: &provider, Weight: 1.0, Priority: 1},
	}
	rule := &configstoreTables.TableRoutingRule{
		SelectionStrategy: routing.SelectionStrategyCheapest,
		Targets:           original,
	}

	normalizeRoutingRuleResponse(rule)

	assert.Equal(t, 1.0, original[0].Weight, "the source slice must not be touched")
	assert.Equal(t, 1.0, original[1].Weight)
	// And the rule's own slice must now be the cleared copy.
	assert.Equal(t, 0.0, rule.Targets[0].Weight)
	assert.Equal(t, 0.0, rule.Targets[1].Weight)
}
