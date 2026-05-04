import { describe, expect, it } from "vitest";
import { redistributeWeightsEvenly } from "./routingRules";

// Tolerance matches the routing rule sheet's validateRoutingTargets check
// (Math.abs(total - 1) > 0.001 is the failure condition there).
const SUM_TO_ONE_TOLERANCE = 1e-3;

describe("redistributeWeightsEvenly", () => {
	it("returns empty array for non-positive counts", () => {
		expect(redistributeWeightsEvenly(0)).toEqual([]);
		expect(redistributeWeightsEvenly(-3)).toEqual([]);
	});

	it("gives a single target weight 1", () => {
		expect(redistributeWeightsEvenly(1)).toEqual([1]);
	});

	it("splits two targets evenly", () => {
		const weights = redistributeWeightsEvenly(2);
		expect(weights).toEqual([0.5, 0.5]);
		expect(weights.reduce((a, b) => a + b, 0)).toBeCloseTo(1, 6);
	});

	it("rounds three-way split with remainder absorbed by the last entry", () => {
		const weights = redistributeWeightsEvenly(3);
		// 1/3 → 0.3333; the last entry takes 1 - 2*0.3333 = 0.3334 so the
		// total is exactly 1.0 within the validator's tolerance.
		expect(weights).toEqual([0.3333, 0.3333, 0.3334]);
		expect(Math.abs(weights.reduce((a, b) => a + b, 0) - 1)).toBeLessThanOrEqual(SUM_TO_ONE_TOLERANCE);
	});

	it("handles seven-way split summing to 1 within tolerance", () => {
		const weights = redistributeWeightsEvenly(7);
		expect(weights).toHaveLength(7);
		const total = weights.reduce((a, b) => a + b, 0);
		expect(Math.abs(total - 1)).toBeLessThanOrEqual(SUM_TO_ONE_TOLERANCE);
		// All but the last entry should be the same rounded value.
		for (let i = 0; i < weights.length - 1; i++) {
			expect(weights[i]).toEqual(weights[0]);
		}
	});

	it("never returns weights that fail validateRoutingTargets sum-to-1 check", () => {
		// Sweep counts 1..20 to catch any rounding artifacts that drift outside
		// the 0.001 tolerance the save-validator enforces.
		for (let n = 1; n <= 20; n++) {
			const weights = redistributeWeightsEvenly(n);
			const total = weights.reduce((a, b) => a + b, 0);
			expect(Math.abs(total - 1)).toBeLessThanOrEqual(SUM_TO_ONE_TOLERANCE);
		}
	});

	it("returns positive weights for every target", () => {
		// validateRoutingTargets rejects weights <= 0 — make sure we never
		// produce a 0 or negative entry from rounding artifacts.
		for (let n = 1; n <= 20; n++) {
			const weights = redistributeWeightsEvenly(n);
			weights.forEach((w, i) => {
				expect(w).toBeGreaterThan(0);
			});
		}
	});
});
