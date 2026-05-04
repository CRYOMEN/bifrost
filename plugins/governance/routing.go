package governance

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/maximhq/bifrost/core/schemas"
	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/maximhq/bifrost/framework/modelcatalog"
	"github.com/maximhq/bifrost/framework/routing"
)

// SelectionStrategy values for TableRoutingRule.SelectionStrategy. Re-exported
// from framework/routing so callers within the governance plugin don't need a
// second import for the same constants.
const (
	SelectionStrategyWeighted = routing.SelectionStrategyWeighted
	SelectionStrategyCheapest = routing.SelectionStrategyCheapest
)

// DefaultRoutingChainMaxDepth is the default maximum depth for routing rule chain evaluation.
const DefaultRoutingChainMaxDepth = 10

// ScopeLevel represents a level in the scope precedence hierarchy
type ScopeLevel struct {
	ScopeName string // "virtual_key", "team", "customer", or "global"
	ScopeID   string // empty string for global scope
}

// RoutingDecision is the output of routing rule evaluation
// Represents which provider/model to route to and fallback chain
type RoutingDecision struct {
	Provider        string   // Primary provider (e.g., "openai", "azure")
	Model           string   // Model to use (or empty to use original)
	KeyID           string   // Optional: pin a specific API key by UUID ("" = no pin)
	Fallbacks       []string // Fallback chain: ["provider/model", ...]
	MatchedRuleID   string   // ID of the rule that matched
	MatchedRuleName string   // Name of the rule that matched
}

// RoutingContext holds all data needed for routing rule evaluation
// Reuses existing configstore table types for VirtualKey, Team, Customer
type RoutingContext struct {
	VirtualKey               *configstoreTables.TableVirtualKey // nil if no VK
	Provider                 schemas.ModelProvider              // Current provider
	Model                    string                             // Current model
	RequestType              string                             // Normalized request type (e.g., "chat_completion", "embedding") from HTTP context
	Fallbacks                []string                           // Fallback chain: ["provider/model", ...]
	Headers                  map[string]string                  // Request headers for dynamic routing
	QueryParams              map[string]string                  // Query parameters for dynamic routing
	Body                     map[string]any                     // Decoded request body for cost-formula extraction (cheapest strategy only); may be nil
	BudgetAndRateLimitStatus *BudgetAndRateLimitStatus          // Budget and rate limit status by provider/model
}

type RoutingEngine struct {
	store         GovernanceStore
	logger        schemas.Logger
	chainMaxDepth *int                       // pointer to live config value; changes are reflected immediately
	modelCatalog  *modelcatalog.ModelCatalog // optional; required for the "cheapest" selection strategy
}

// NewRoutingEngine creates a new RoutingEngine. modelCatalog may be nil; rules
// using the "cheapest" selection strategy require a non-nil catalog and will
// fail to select a target when one is not configured.
func NewRoutingEngine(store GovernanceStore, logger schemas.Logger, chainMaxDepth *int, modelCatalog *modelcatalog.ModelCatalog) (*RoutingEngine, error) {
	if store == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}
	if logger == nil {
		return nil, fmt.Errorf("logger cannot be nil")
	}
	if chainMaxDepth == nil {
		return nil, fmt.Errorf("chainMaxDepth cannot be nil")
	}
	if *chainMaxDepth <= 0 {
		return nil, fmt.Errorf("chainMaxDepth must be greater than 0")
	}

	return &RoutingEngine{
		store:         store,
		logger:        logger,
		chainMaxDepth: chainMaxDepth,
		modelCatalog:  modelCatalog,
	}, nil
}

// EvaluateRoutingRules evaluates routing rules for a given context and returns a routing decision.
// Implements scope precedence: VirtualKey > Team > Customer > Global (first-match-wins within each iteration).
// When a matched rule has chain_rule=true, the resolved provider/model is fed back into the evaluator
// and the full scope chain is re-evaluated with the updated context. This repeats until:
//  1. No rule matches the current context
//  2. A terminal rule matches (chain_rule=false, the default)
//  3. Every chain-rule that could match has already fired once (all candidates exhausted)
//  4. The chain exceeds the configured max depth (chainMaxDepth, default 10)
func (re *RoutingEngine) EvaluateRoutingRules(ctx *schemas.BifrostContext, routingCtx *RoutingContext) (*RoutingDecision, error) {
	if routingCtx == nil {
		return nil, fmt.Errorf("routing context cannot be nil")
	}

	re.logger.Debug("[RoutingEngine] Starting rule evaluation for provider=%s, model=%s", routingCtx.Provider, routingCtx.Model)

	// Mutable provider/model that advances through the chain; all other context fields are immutable.
	currentProvider := routingCtx.Provider
	currentModel := routingCtx.Model

	// Track which rule IDs have already fired to prevent a rule from matching more than once per chain.
	// This allows a self-looping rule (target == current state) to fire once and then let subsequent
	// rules in the chain run, rather than halting with a cycle error.
	visitedRuleIDs := map[string]struct{}{}

	// Build scope chain once — it's based on the immutable VirtualKey and won't change across chain steps.
	scopeChain := buildScopeChain(routingCtx.VirtualKey)

	// Cache rules per scope upfront to avoid redundant store lookups when rules chain
	// and we re-evaluate the scope hierarchy on subsequent steps.
	rulesPerScope := make(map[ScopeLevel][]*configstoreTables.TableRoutingRule, len(scopeChain))
	for _, scope := range scopeChain {
		rules := re.store.GetScopedRoutingRules(ctx, scope.ScopeName, scope.ScopeID)
		if len(rules) == 0 {
			continue
		}
		re.logger.Debug("[RoutingEngine] Loaded %d rules for scope=%s, scopeID=%s", len(rules), scope.ScopeName, scope.ScopeID)
		rulesPerScope[scope] = rules
	}

	if len(rulesPerScope) == 0 {
		re.logger.Debug("[RoutingEngine] No routing rules found for any scope, skipping evaluation")
		return nil, nil
	}

	ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo,
		fmt.Sprintf("Evaluating routing rules for model=%s, provider=%s, requestType=%s", routingCtx.Model, routingCtx.Provider, routingCtx.RequestType))
	ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo, fmt.Sprintf("Scope chain: %v", scopeChainToStrings(scopeChain)))

	var finalDecision *RoutingDecision

	for chainStep := 0; ; chainStep++ {
		// TERMINATION 4: Chain exceeded configured max depth.
		maxDepth := *re.chainMaxDepth
		if chainStep >= maxDepth {
			re.logger.Warn("[RoutingEngine] Routing rule chain exceeded max depth (%d), stopping", maxDepth)
			ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelWarn, fmt.Sprintf("Chain exceeded max depth (%d) at step %d, stopping. Final resolved: provider=%s, model=%s", maxDepth, chainStep, currentProvider, currentModel))
			break
		}

		if chainStep > 0 {
			ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo, fmt.Sprintf("Chain step %d: re-evaluating with provider=%s, model=%s", chainStep, currentProvider, currentModel))
		}

		// Build CEL variables for the current chain step's provider/model.
		iterCtx := *routingCtx
		iterCtx.Provider = currentProvider
		iterCtx.Model = currentModel
		// Refresh budget/rate-limit status for the current provider/model so chained
		// rules that test budget_used, tokens_used, or request see fresh data.
		iterCtx.BudgetAndRateLimitStatus = re.store.GetBudgetAndRateLimitStatus(ctx, currentModel, currentProvider, routingCtx.VirtualKey, nil, nil, nil)

		variables, err := extractRoutingVariables(&iterCtx)
		if err != nil {
			re.logger.Error("[RoutingEngine] Failed to extract routing variables: %v", err)
			ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelError, fmt.Sprintf("Failed to extract routing variables: %v", err))
			return nil, fmt.Errorf("failed to extract routing variables: %w", err)
		}

		re.logger.Debug("[RoutingEngine] Chain Step: %d", chainStep)

		var stepDecision *RoutingDecision
		var matchedRule *configstoreTables.TableRoutingRule
		var matchedTargetWeight float64

	outerLoop:
		for _, scope := range scopeChain {
			rules, ok := rulesPerScope[scope]
			if !ok {
				continue
			}
			re.logger.Debug("[RoutingEngine] Evaluating scope=%s, scopeID=%s, ruleCount=%d", scope.ScopeName, scope.ScopeID, len(rules))

			ruleNames := make([]string, 0, len(rules))
			for _, r := range rules {
				ruleNames = append(ruleNames, r.Name)
			}

			ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo, fmt.Sprintf("Evaluating scope %s: %d rules [%s]", scope.ScopeName, len(rules), strings.Join(ruleNames, ", ")))

			for _, rule := range rules {
				if _, fired := visitedRuleIDs[rule.ID]; fired {
					re.logger.Debug("[RoutingEngine] Skipping rule %s (already fired this chain)", rule.Name)
					ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo, fmt.Sprintf("Rule '%s' skipped: already fired in this chain", rule.Name))
					continue
				}
				re.logger.Debug("[RoutingEngine] Evaluating rule: name=%s, expression=%s", rule.Name, rule.CelExpression)

				program, err := re.store.GetRoutingProgram(ctx, rule)
				if err != nil {
					re.logger.Warn("[RoutingEngine] Failed to compile rule %s: %v", rule.Name, err)
					ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelError, fmt.Sprintf("Rule '%s' skipped: compile error: %v", rule.Name, err))
					continue
				}

				matched, err := evaluateCELExpression(program, variables)
				if err != nil {
					re.logger.Warn("[RoutingEngine] Failed to evaluate rule %s: %v", rule.Name, err)
					ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelError, fmt.Sprintf("Rule '%s' skipped: eval error: %v", rule.Name, err))
					continue
				}

				re.logger.Debug("[RoutingEngine] Rule %s evaluation result: matched=%v", rule.Name, matched)

				if !matched {
					ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo,
						fmt.Sprintf("Rule '%s' [%s] → no match (%s)", rule.Name, rule.CelExpression, buildNoMatchContext(rule.CelExpression, variables)))
					continue
				}

				var target configstoreTables.TableRoutingTarget
				var targetCost float64
				var ok bool
				switch rule.SelectionStrategy {
				case SelectionStrategyCheapest:
					target, targetCost, ok = re.selectCheapestTarget(ctx, rule, &iterCtx, currentProvider, currentModel)
					if !ok {
						re.logger.Debug("[RoutingEngine] Rule %s (cheapest) matched but produced no priceable targets, skipping", rule.Name)
						ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelWarn, fmt.Sprintf("Rule '%s' [%s] → matched but cheapest selector produced no decision", rule.Name, rule.CelExpression))
						continue
					}
					schemas.AppendToContextList(ctx, schemas.BifrostContextKeyRoutingEnginesUsed, schemas.RoutingEngineCostFormula)
				default:
					target, ok = selectWeightedTarget(rule.Targets)
					if !ok {
						re.logger.Debug("[RoutingEngine] Rule %s matched but has no valid targets (empty list or all-negative weights), skipping — note: all-zero weights use uniform selection and would not reach here", rule.Name)
						ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelError, fmt.Sprintf("Rule '%s' [%s] → matched but no valid targets (empty or all-negative weights), skipping", rule.Name, rule.CelExpression))
						continue
					}
				}

				provider := string(currentProvider)
				if target.Provider != nil && *target.Provider != "" {
					provider = *target.Provider
				}

				model := currentModel
				if target.Model != nil && *target.Model != "" {
					model = *target.Model
				}

				keyID := ""
				if target.KeyID != nil {
					keyID = *target.KeyID
				}

				stepDecision = &RoutingDecision{
					Provider:        provider,
					Model:           model,
					KeyID:           keyID,
					Fallbacks:       rule.ParsedFallbacks,
					MatchedRuleID:   rule.ID,
					MatchedRuleName: rule.Name,
				}
				matchedRule = rule
				if rule.SelectionStrategy == SelectionStrategyCheapest {
					// Reuse the matchedTargetWeight slot to surface the picked
					// target's predicted cost for the trace line below; weight
					// is meaningless for the cheapest path.
					matchedTargetWeight = targetCost
				} else {
					matchedTargetWeight = target.Weight
				}
				break outerLoop
			}
		}

		// TERMINATION 1: No rule matched this iteration.
		if stepDecision == nil {
			break
		}

		// Accumulate: last match wins for all fields.
		finalDecision = stepDecision
		ctx.SetValue(schemas.BifrostContextKeyGovernanceRoutingRuleID, stepDecision.MatchedRuleID)
		ctx.SetValue(schemas.BifrostContextKeyGovernanceRoutingRuleName, stepDecision.MatchedRuleName)

		chainSuffix := ""
		if matchedRule.ChainRule {
			chainSuffix = " [chain_rule=true, continuing]"
		}
		// Trace label varies by selection strategy: weight for the legacy
		// weighted random path, predicted cost for the cheapest path.
		selectorLabel := fmt.Sprintf("weight=%.2f", matchedTargetWeight)
		if matchedRule.SelectionStrategy == SelectionStrategyCheapest {
			selectorLabel = fmt.Sprintf("cost=%.6f", matchedTargetWeight)
		}
		re.logger.Debug("[RoutingEngine] Rule matched! Selected target (%s): provider=%s, model=%s, fallbacks=%v%s", selectorLabel, stepDecision.Provider, stepDecision.Model, stepDecision.Fallbacks, chainSuffix)
		ctx.AppendRoutingEngineLog(schemas.RoutingEngineRoutingRule, schemas.LogLevelInfo, fmt.Sprintf("Rule '%s' [%s] → matched, selected target (%s): provider=%s, model=%s, fallbacks=%v%s", matchedRule.Name, matchedRule.CelExpression, selectorLabel, stepDecision.Provider, stepDecision.Model, stepDecision.Fallbacks, chainSuffix))

		// TERMINATION 2: Rule is terminal (chain_rule=false, the default).
		if !matchedRule.ChainRule {
			break
		}

		// Mark this chain-rule as fired; it will be skipped in all subsequent chain steps.
		visitedRuleIDs[matchedRule.ID] = struct{}{}

		// Advance context for next chain iteration.
		currentProvider = schemas.ModelProvider(stepDecision.Provider)
		currentModel = stepDecision.Model
	}

	if finalDecision == nil {
		re.logger.Debug("[RoutingEngine] No routing rule matched, using default routing")
	}
	return finalDecision, nil
}

// selectCheapestTarget evaluates each routing target's pricing formula against
// the current request and returns the target with the lowest predicted cost.
// Targets that fail estimation (no override, no formula, eval error) are
// skipped with a warn log; admins relying on the cheapest strategy are
// expected to attach formulas to every candidate. When two targets evaluate
// to the same cost, the one with the lower Priority value wins.
//
// Returns:
//   - the picked target and its predicted cost
//   - ok=false when there are no valid candidates (all targets failed
//     estimation, the model catalog isn't wired, or the rule has no targets)
func (re *RoutingEngine) selectCheapestTarget(
	bfCtx *schemas.BifrostContext,
	rule *configstoreTables.TableRoutingRule,
	routingCtx *RoutingContext,
	currentProvider schemas.ModelProvider,
	currentModel string,
) (configstoreTables.TableRoutingTarget, float64, bool) {
	if re.modelCatalog == nil {
		re.logger.Warn("[RoutingEngine] Rule %s uses cheapest strategy but no model catalog is wired into the routing engine", rule.Name)
		bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelError,
			fmt.Sprintf("Rule '%s' uses 'cheapest' strategy but model catalog is not wired into routing engine", rule.Name))
		return configstoreTables.TableRoutingTarget{}, 0, false
	}
	if len(rule.Targets) == 0 {
		return configstoreTables.TableRoutingTarget{}, 0, false
	}

	requestType := schemas.RequestType(routingCtx.RequestType)

	type scored struct {
		target   configstoreTables.TableRoutingTarget
		provider string
		model    string
		cost     float64
	}
	var winners []scored

	for _, t := range rule.Targets {
		// Resolve concrete (provider, model) for this candidate; nil target
		// fields fall back to the incoming request's values.
		provider := string(currentProvider)
		if t.Provider != nil && *t.Provider != "" {
			provider = *t.Provider
		}
		model := currentModel
		if t.Model != nil && *t.Model != "" {
			model = *t.Model
		}

		// Build estimate input from the request body. When the body is unset
		// (e.g. SDK callers that haven't materialized one), the input still
		// carries provider/model/request_type so constant-formula candidates
		// can be priced.
		var input *modelcatalog.EstimateInput
		if routingCtx.Body != nil {
			extracted, err := re.modelCatalog.ExtractEstimateInputFromBody(routingCtx.Body, requestType, provider, model)
			if err != nil {
				re.logger.Debug("[RoutingEngine] Rule %s candidate %s/%s skipped: body extraction failed: %v", rule.Name, provider, model, err)
				bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelWarn,
					fmt.Sprintf("Rule '%s' candidate %s/%s skipped: body extraction failed: %v", rule.Name, provider, model, err))
				continue
			}
			input = extracted
		} else {
			input = &modelcatalog.EstimateInput{Provider: provider, Model: model, RequestType: requestType}
		}

		scopes := modelcatalog.PricingLookupScopesFromContext(bfCtx, provider)
		if scopes == nil {
			scopes = &modelcatalog.PricingLookupScopes{Provider: provider}
		}

		cost, err := re.modelCatalog.EstimateCost(input, *scopes)
		if err != nil {
			re.logger.Debug("[RoutingEngine] Rule %s candidate %s/%s skipped: %v", rule.Name, provider, model, err)
			bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelWarn,
				fmt.Sprintf("Rule '%s' candidate %s/%s skipped: %v", rule.Name, provider, model, err))
			continue
		}
		winners = append(winners, scored{target: t, provider: provider, model: model, cost: cost})
		bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelInfo,
			fmt.Sprintf("Rule '%s' candidate %s/%s estimated cost=%.6f", rule.Name, provider, model, cost))
	}

	if len(winners) == 0 {
		bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelError,
			fmt.Sprintf("Rule '%s' produced no priceable candidates; rule yields no decision", rule.Name))
		return configstoreTables.TableRoutingTarget{}, 0, false
	}

	// Stable sort by (cost asc, Priority asc) — cheapest wins, ties broken by
	// administrator-set target priority.
	sort.SliceStable(winners, func(i, j int) bool {
		if winners[i].cost != winners[j].cost {
			return winners[i].cost < winners[j].cost
		}
		return winners[i].target.Priority < winners[j].target.Priority
	})

	chosen := winners[0]
	bfCtx.AppendRoutingEngineLog(schemas.RoutingEngineCostFormula, schemas.LogLevelInfo,
		fmt.Sprintf("Rule '%s' chose %s/%s (cost=%.6f) — cheapest of %d candidates",
			rule.Name, chosen.provider, chosen.model, chosen.cost, len(winners)))
	return chosen.target, chosen.cost, true
}

// selectWeightedTarget picks one target from the slice using weighted random selection.
// Each target's Weight contributes proportionally to its probability of being chosen.
// Weights do not need to be normalised to 100; the function normalises internally.
// Returns ok=false only when len(targets)==0 or all targets have negative weights (filtered out).
// When all valid targets have weight==0 the function falls back to uniform random selection
// and still returns ok=true, so zero-weight targets are valid and handled.
func selectWeightedTarget(targets []configstoreTables.TableRoutingTarget) (configstoreTables.TableRoutingTarget, bool) {
	if len(targets) == 0 {
		return configstoreTables.TableRoutingTarget{}, false
	}

	// Filter out negative weights as a precaution against malformed DB data.
	// Negative weights are blocked at write time by validateRoutingTargets, but
	// we guard here defensively so a bad row cannot corrupt the cumulative range.
	valid := make([]configstoreTables.TableRoutingTarget, 0, len(targets))
	for _, t := range targets {
		if t.Weight >= 0 {
			valid = append(valid, t)
		}
	}
	if len(valid) == 0 {
		return configstoreTables.TableRoutingTarget{}, false
	}

	total := 0.0
	for _, t := range valid {
		total += t.Weight
	}

	// All weights are 0 — select uniformly at random among valid targets.
	if total == 0 {
		return valid[rand.IntN(len(valid))], true
	}

	if len(valid) == 1 {
		return valid[0], true
	}

	r := rand.Float64() * total
	cumulative := 0.0
	for _, t := range valid {
		cumulative += t.Weight
		if r < cumulative {
			return t, true
		}
	}
	return valid[len(valid)-1], true
}

// buildScopeChain builds the scope evaluation chain based on organizational hierarchy
// Returns scope levels in precedence order (highest to lowest)
// VirtualKey > Team > Customer > Global
func buildScopeChain(virtualKey *configstoreTables.TableVirtualKey) []ScopeLevel {
	var chain []ScopeLevel

	// VirtualKey level (highest precedence)
	if virtualKey != nil {
		chain = append(chain, ScopeLevel{
			ScopeName: "virtual_key",
			ScopeID:   virtualKey.ID,
		})

		// Team level
		if virtualKey.Team != nil {
			chain = append(chain, ScopeLevel{
				ScopeName: "team",
				ScopeID:   virtualKey.Team.ID,
			})

			// Customer level (from Team)
			if virtualKey.Team.Customer != nil {
				chain = append(chain, ScopeLevel{
					ScopeName: "customer",
					ScopeID:   virtualKey.Team.Customer.ID,
				})
			}
		} else if virtualKey.Customer != nil {
			// Customer level (VK attached directly to customer, no Team)
			chain = append(chain, ScopeLevel{
				ScopeName: "customer",
				ScopeID:   virtualKey.Customer.ID,
			})
		}
	}

	// Global level (lowest precedence)
	chain = append(chain, ScopeLevel{
		ScopeName: "global",
		ScopeID:   "",
	})

	return chain
}

// evaluateCELExpression evaluates a compiled CEL program with given variables
func evaluateCELExpression(program cel.Program, variables map[string]any) (bool, error) {
	if program == nil {
		return false, fmt.Errorf("CEL program is nil")
	}

	// Evaluate the program
	out, _, err := program.Eval(variables)
	if err != nil {
		// Gracefully handle "no such key" errors - when a header/param is missing, treat as non-match
		if strings.Contains(err.Error(), "no such key") {
			return false, nil
		}
		return false, fmt.Errorf("CEL evaluation error: %w", err)
	}

	// Convert result to boolean
	matched, ok := out.Value().(bool)
	if !ok {
		return false, fmt.Errorf("CEL expression did not return boolean, got: %T", out.Value())
	}

	return matched, nil
}

// extractRoutingVariables builds a map of CEL variables from routing context
// This map is used to evaluate CEL expressions in routing rules
func extractRoutingVariables(ctx *RoutingContext) (map[string]interface{}, error) {
	if ctx == nil {
		return nil, fmt.Errorf("routing context cannot be nil")
	}

	variables := make(map[string]interface{})

	// Basic request context
	variables["model"] = ctx.Model
	variables["provider"] = string(ctx.Provider)
	variables["request_type"] = ctx.RequestType // Normalized request type (e.g., "chat_completion", "embedding")

	// Headers and params - normalize headers to lowercase keys for case-insensitive CEL matching
	// This allows CEL expressions like headers["content-type"] to work regardless of how the header was sent
	normalizedHeaders := make(map[string]string)
	if ctx.Headers != nil {
		for k, v := range ctx.Headers {
			// Store with lowercase key for case-insensitive matching in CEL
			normalizedHeaders[strings.ToLower(k)] = v
		}
	}
	variables["headers"] = normalizedHeaders

	// Normalize query params to lowercase keys for case-insensitive CEL matching
	normalizedParams := make(map[string]string)
	if ctx.QueryParams != nil {
		for k, v := range ctx.QueryParams {
			normalizedParams[strings.ToLower(k)] = v
		}
	}
	variables["params"] = normalizedParams

	// Extract VirtualKey context if available
	if ctx.VirtualKey != nil {
		variables["virtual_key_id"] = ctx.VirtualKey.ID
		variables["virtual_key_name"] = ctx.VirtualKey.Name
	} else {
		variables["virtual_key_id"] = ""
		variables["virtual_key_name"] = ""
	}

	// Extract Team context if available (from VirtualKey)
	if ctx.VirtualKey != nil && ctx.VirtualKey.Team != nil {
		variables["team_id"] = ctx.VirtualKey.Team.ID
		variables["team_name"] = ctx.VirtualKey.Team.Name
	} else {
		variables["team_id"] = ""
		variables["team_name"] = ""
	}

	// Extract Customer context if available (from Team or directly from VirtualKey)
	if ctx.VirtualKey != nil {
		if ctx.VirtualKey.Team != nil && ctx.VirtualKey.Team.Customer != nil {
			variables["customer_id"] = ctx.VirtualKey.Team.Customer.ID
			variables["customer_name"] = ctx.VirtualKey.Team.Customer.Name
		} else if ctx.VirtualKey.Customer != nil {
			variables["customer_id"] = ctx.VirtualKey.Customer.ID
			variables["customer_name"] = ctx.VirtualKey.Customer.Name
		} else {
			variables["customer_id"] = ""
			variables["customer_name"] = ""
		}
	} else {
		variables["customer_id"] = ""
		variables["customer_name"] = ""
	}

	// Populate budget and rate limit variables for current provider/model combination
	if ctx.BudgetAndRateLimitStatus != nil {
		variables["budget_used"] = ctx.BudgetAndRateLimitStatus.BudgetPercentUsed
		variables["tokens_used"] = ctx.BudgetAndRateLimitStatus.RateLimitTokenPercentUsed
		variables["request"] = ctx.BudgetAndRateLimitStatus.RateLimitRequestPercentUsed
	} else {
		// No budget/rate limit configured, provide 0 values
		variables["budget_used"] = 0.0
		variables["tokens_used"] = 0.0
		variables["request"] = 0.0
	}

	return variables, nil
}

// scopeChainToStrings converts a scope chain to a string representation for logging
func scopeChainToStrings(chain []ScopeLevel) []string {
	scopes := make([]string, 0, len(chain))
	for _, scope := range chain {
		if scope.ScopeID == "" {
			scopes = append(scopes, scope.ScopeName)
		} else {
			scopes = append(scopes, fmt.Sprintf("%s(%s)", scope.ScopeName, scope.ScopeID))
		}
	}
	return scopes
}

// buildNoMatchContext builds a compact debug string of scalar variables plus
// only the headers/params keys actually referenced in the CEL expression.
func buildNoMatchContext(expr string, variables map[string]any) string {
	parts := []string{
		fmt.Sprintf("model=%q", variables["model"]),
		fmt.Sprintf("provider=%q", variables["provider"]),
		fmt.Sprintf("request_type=%q", variables["request_type"]),
		fmt.Sprintf("budget_used=%.1f%%", variables["budget_used"]),
		fmt.Sprintf("tokens_used=%.1f%%", variables["tokens_used"]),
		fmt.Sprintf("request=%.1f%%", variables["request"]),
	}
	for _, mapName := range []string{"headers", "params"} {
		keys := extractMapKeysFromCEL(expr, mapName)
		if len(keys) == 0 {
			continue
		}
		if m, ok := variables[mapName].(map[string]string); ok {
			kvs := make([]string, 0, len(keys))
			for _, k := range keys {
				if _, exists := m[k]; exists {
					kvs = append(kvs, k+"=<present>")
				} else {
					kvs = append(kvs, k+"=<missing>")
				}
			}
			parts = append(parts, mapName+"("+strings.Join(kvs, ", ")+")")
		}
	}
	return strings.Join(parts, ", ")
}

// celMapKeyRegexCache caches one *regexp.Regexp per mapName to avoid
// recompiling on every call. Lazy and concurrent-safe via sync.Map's
// LoadOrStore atomicity; benign duplicate compiles on first concurrent miss.
var celMapKeyRegexCache sync.Map // map[string]*regexp.Regexp

// extractMapKeysFromCEL extracts unique map access keys for mapName from a CEL expression.
// Handles mapName["key"], mapName['key'], and mapName.key patterns.
func extractMapKeysFromCEL(expr, mapName string) []string {
	v, ok := celMapKeyRegexCache.Load(mapName)
	if !ok {
		quoted := regexp.QuoteMeta(mapName)
		compiled := regexp.MustCompile(quoted + `\["([^"]+)"\]|` + quoted + `\['([^']+)'\]|` + quoted + `\.([a-zA-Z_][a-zA-Z0-9_]*)`)
		v, _ = celMapKeyRegexCache.LoadOrStore(mapName, compiled)
	}
	re := v.(*regexp.Regexp)
	seen := map[string]struct{}{}
	var keys []string
	for _, m := range re.FindAllStringSubmatch(expr, -1) {
		for _, cap := range m[1:] {
			if cap != "" {
				if _, dup := seen[cap]; !dup {
					seen[cap] = struct{}{}
					keys = append(keys, cap)
				}
				break
			}
		}
	}
	return keys
}

// createCELEnvironment creates a new CEL environment for routing rules
func createCELEnvironment() (*cel.Env, error) {
	return cel.NewEnv(
		// Basic request context
		cel.Variable("model", cel.StringType),
		cel.Variable("provider", cel.StringType),
		cel.Variable("request_type", cel.StringType), // Normalized request type (e.g., "chat_completion", "embedding", "text_completion")

		// Headers and params (dynamic from request)
		cel.Variable("headers", cel.MapType(cel.StringType, cel.StringType)),
		cel.Variable("params", cel.MapType(cel.StringType, cel.StringType)),

		// VirtualKey/Team/Customer context
		cel.Variable("virtual_key_id", cel.StringType),
		cel.Variable("virtual_key_name", cel.StringType),
		cel.Variable("team_id", cel.StringType),
		cel.Variable("team_name", cel.StringType),
		cel.Variable("customer_id", cel.StringType),
		cel.Variable("customer_name", cel.StringType),

		// Rate limit & budget status (real-time capacity metrics as percentages)
		cel.Variable("tokens_used", cel.DoubleType),
		cel.Variable("request", cel.DoubleType),
		cel.Variable("budget_used", cel.DoubleType),
	)
}
