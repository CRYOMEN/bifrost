"use client";

import { Button } from "@/components/ui/button";
import { FormControl, FormDescription, FormField, FormItem, FormLabel, FormMessage } from "@/components/ui/form";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { getErrorMessage, useTestPricingOverrideFormulaMutation } from "@/lib/store";
import { RequestType } from "@/lib/types/config";
import { TestPricingOverrideFormulaRequest } from "@/lib/types/governance";
import { Play } from "lucide-react";
import { useMemo, useState } from "react";
import { Control } from "react-hook-form";

// CLEAR_VAR_SENTINEL is the SelectItem value used to represent "no choice"
// in the test variables panel. Radix Select forbids empty-string item values,
// so the bool/enum variants encode the cleared state as this sentinel and
// translate it back to "" when writing into the variableValues map. The map's
// "" entry is the signal to buildVariables() that the variable should be
// omitted from the test payload entirely.
const CLEAR_VAR_SENTINEL = "__clear__";

// VariableField describes one test variable shown in the live-preview panel.
// Variables are keyed by name to align with the CEL environment declared in
// framework/modelcatalog/formula. The set surfaced to the admin depends on
// the override's request_type so the panel does not overwhelm with fields
// irrelevant to the selected mode.
//
// label: the human-readable description (e.g. "Number of reference videos").
// The CEL identifier (`name`) is rendered alongside in monospace so users see
// both the friendly description and the exact symbol they can reference in
// the formula textarea.
interface VariableField {
	name: string;
	label: string;
	kind: "number" | "string" | "bool";
	placeholder?: string;
	options?: string[]; // for enums (e.g. resolution)
}

const SHARED_VARIABLES: VariableField[] = [
	{ name: "service_tier", label: "Service tier", kind: "string", placeholder: "default | priority | flex" },
];

const VARIABLES_BY_REQUEST_TYPE: Partial<Record<RequestType, VariableField[]>> = {
	chat_completion: [
		{ name: "prompt_tokens", label: "Prompt tokens", kind: "number", placeholder: "1000" },
		{ name: "completion_tokens", label: "Completion tokens (or max_completion_tokens)", kind: "number", placeholder: "500" },
		{ name: "cached_read_tokens", label: "Cached read tokens", kind: "number", placeholder: "0" },
		{ name: "cached_write_tokens", label: "Cached write tokens", kind: "number", placeholder: "0" },
		{ name: "reasoning_effort", label: "Reasoning effort", kind: "string", placeholder: "low | medium | high" },
	],
	text_completion: [
		{ name: "prompt_tokens", label: "Prompt tokens", kind: "number" },
		{ name: "completion_tokens", label: "Completion tokens", kind: "number" },
	],
	responses: [
		{ name: "prompt_tokens", label: "Prompt tokens", kind: "number" },
		{ name: "completion_tokens", label: "Completion tokens", kind: "number" },
		{ name: "reasoning_effort", label: "Reasoning effort", kind: "string" },
	],
	embedding: [
		{ name: "prompt_tokens", label: "Prompt tokens", kind: "number" },
	],
	rerank: [
		{ name: "prompt_tokens", label: "Prompt tokens", kind: "number" },
		{ name: "completion_tokens", label: "Completion tokens", kind: "number" },
	],
	image_generation: [
		{ name: "image_count", label: "Image count", kind: "number", placeholder: "1" },
		{ name: "image_width", label: "Image width (px)", kind: "number", placeholder: "1024" },
		{ name: "image_height", label: "Image height (px)", kind: "number", placeholder: "1024" },
		{ name: "image_quality", label: "Image quality", kind: "string", placeholder: "low | medium | high | auto" },
	],
	speech: [
		{ name: "audio_input_chars", label: "Audio input chars", kind: "number" },
		{ name: "audio_seconds", label: "Audio seconds", kind: "number" },
	],
	transcription: [
		{ name: "audio_seconds", label: "Audio seconds", kind: "number" },
	],
	video_generation: [
		{ name: "duration_seconds", label: "Duration (seconds)", kind: "number", placeholder: "5" },
		{
			name: "resolution",
			label: "Resolution",
			kind: "string",
			placeholder: "480p | 720p | 1080p",
			options: ["480p", "720p", "1080p"],
		},
		{ name: "ratio", label: "Aspect ratio", kind: "string", placeholder: "16:9" },
		{ name: "generate_audio", label: "Generate audio", kind: "bool" },
		{ name: "num_reference_images", label: "Number of reference images", kind: "number" },
		{ name: "num_reference_videos", label: "Number of reference videos", kind: "number" },
		{ name: "num_reference_audios", label: "Number of reference audios", kind: "number" },
	],
	ocr: [
		{ name: "pages_processed", label: "Pages processed", kind: "number" },
		{ name: "is_annotated", label: "Annotated", kind: "bool" },
	],
};

interface FormulaEditorProps {
	// react-hook-form Control — typed loosely to avoid coupling to the FormState
	// type that lives in the parent file; the only field used is "formulaCEL".
	control: Control<any>;
	// The selected request types from the parent form. The variables panel
	// only renders when exactly one type is selected, since formulas are
	// scoped to a single mode.
	selectedRequestTypes: RequestType[];
	// Provider/model from the parent form, exposed to the formula as
	// model/provider variables during the test run.
	provider?: string;
	model?: string;
}

// FormulaEditor renders the CEL formula textarea, the live-preview variables
// panel, the Test button, and the result/error display. It is intentionally
// stateful only for the variables panel and the last-test result; the formula
// itself lives in the parent's react-hook-form state.
export function FormulaEditor({ control, selectedRequestTypes, provider, model }: FormulaEditorProps) {
	const [variableValues, setVariableValues] = useState<Record<string, string>>({});
	const [testResult, setTestResult] = useState<{ kind: "ok"; cost: number } | { kind: "err"; message: string } | null>(null);
	const [testFormula, { isLoading }] = useTestPricingOverrideFormulaMutation();

	const variables = useMemo<VariableField[]>(() => {
		if (selectedRequestTypes.length !== 1) return [];
		const rt = selectedRequestTypes[0];
		return [...(VARIABLES_BY_REQUEST_TYPE[rt] ?? []), ...SHARED_VARIABLES];
	}, [selectedRequestTypes]);

	const setVar = (name: string, value: string) => {
		setVariableValues((prev) => ({ ...prev, [name]: value }));
	};

	const buildVariables = (): Record<string, unknown> => {
		const out: Record<string, unknown> = {};
		for (const field of variables) {
			const raw = variableValues[field.name];
			if (raw === undefined || raw === "") continue;
			if (field.kind === "number") {
				const n = Number(raw);
				if (Number.isFinite(n)) out[field.name] = n;
			} else if (field.kind === "bool") {
				out[field.name] = raw === "true";
			} else {
				out[field.name] = raw;
			}
		}
		return out;
	};

	const runTest = async (formulaCEL: string) => {
		setTestResult(null);
		const trimmed = formulaCEL.trim();
		if (!trimmed) {
			setTestResult({ kind: "err", message: "Formula is empty" });
			return;
		}
		const requestType = selectedRequestTypes.length === 1 ? selectedRequestTypes[0] : undefined;
		const payload: TestPricingOverrideFormulaRequest = {
			formula: trimmed,
			request_type: requestType,
			provider,
			model,
			variables: buildVariables(),
		};
		try {
			const res = await testFormula(payload).unwrap();
			setTestResult({ kind: "ok", cost: res.cost });
		} catch (e) {
			setTestResult({ kind: "err", message: getErrorMessage(e) });
		}
	};

	return (
		<FormField
			control={control}
			name="formulaCEL"
			render={({ field }) => (
				<FormItem>
					<FormLabel>
						Formula <span className="text-muted-foreground text-xs font-normal">(CEL, optional — overrides numeric fields when set)</span>
					</FormLabel>
					<FormControl>
						<Textarea
							data-testid="pricing-override-formula-input"
							placeholder={`e.g. duration_seconds * 0.15 + num_reference_images * 0.05`}
							className="font-mono text-sm"
							rows={4}
							{...field}
						/>
					</FormControl>
					<FormDescription className="text-xs">
						Returns USD as a double. When set, the override applies to exactly one request type and replaces the numeric pricing for that type.{" "}
						<a
							href="https://docs.getbifrost.ai/providers/pricing-formulas"
							target="_blank"
							rel="noreferrer"
							className="text-primary underline-offset-2 hover:underline"
						>
							View CEL reference →
						</a>
					</FormDescription>

					{selectedRequestTypes.length === 1 && variables.length > 0 && (
						<div className="bg-muted/40 mt-3 space-y-3 rounded-md border p-3">
							<div className="flex items-center justify-between">
								<Label className="text-xs font-medium">Test variables</Label>
								<Button
									type="button"
									size="sm"
									variant="outline"
									disabled={isLoading || !field.value?.trim()}
									onClick={() => runTest(field.value ?? "")}
									data-testid="pricing-override-formula-test-btn"
								>
									<Play className="mr-1 h-3 w-3" />
									{isLoading ? "Testing…" : "Test formula"}
								</Button>
							</div>
							<div className="grid grid-cols-2 gap-2">
								{variables.map((v) => (
									<div key={v.name} className="space-y-1">
										<Label htmlFor={`fvar-${v.name}`} className="text-muted-foreground flex items-baseline gap-1.5 text-xs">
											<span>{v.label}</span>
											<code className="font-mono text-[10px] opacity-70">{v.name}</code>
										</Label>
										{v.kind === "bool" ? (
											<Select
												value={variableValues[v.name] || CLEAR_VAR_SENTINEL}
												onValueChange={(val) => setVar(v.name, val === CLEAR_VAR_SENTINEL ? "" : val)}
											>
												<SelectTrigger
													id={`fvar-${v.name}`}
													className="h-8 text-sm"
													data-testid={`pricing-override-formula-var-${v.name}`}
												>
													<SelectValue />
												</SelectTrigger>
												<SelectContent>
													<SelectItem value={CLEAR_VAR_SENTINEL}>—</SelectItem>
													<SelectItem value="true">true</SelectItem>
													<SelectItem value="false">false</SelectItem>
												</SelectContent>
											</Select>
										) : v.options ? (
											<Select
												value={variableValues[v.name] || CLEAR_VAR_SENTINEL}
												onValueChange={(val) => setVar(v.name, val === CLEAR_VAR_SENTINEL ? "" : val)}
											>
												<SelectTrigger
													id={`fvar-${v.name}`}
													className="h-8 text-sm"
													data-testid={`pricing-override-formula-var-${v.name}`}
												>
													<SelectValue />
												</SelectTrigger>
												<SelectContent>
													<SelectItem value={CLEAR_VAR_SENTINEL}>—</SelectItem>
													{v.options.map((opt) => (
														<SelectItem key={opt} value={opt}>
															{opt}
														</SelectItem>
													))}
												</SelectContent>
											</Select>
										) : (
											<input
												id={`fvar-${v.name}`}
												type={v.kind === "number" ? "number" : "text"}
												step="any"
												className="border-input bg-background h-8 w-full rounded-md border px-2 text-sm"
												value={variableValues[v.name] ?? ""}
												placeholder={v.placeholder}
												onChange={(e) => setVar(v.name, e.target.value)}
												data-testid={`pricing-override-formula-var-${v.name}`}
											/>
										)}
									</div>
								))}
							</div>
							{testResult?.kind === "ok" && (
								<div className="border-l-2 border-green-500 pl-2 text-xs">
									<span className="text-muted-foreground">Cost: </span>
									<span className="font-mono">${testResult.cost.toFixed(6)}</span>
								</div>
							)}
							{testResult?.kind === "err" && (
								<div className="text-destructive border-l-2 border-red-500 pl-2 text-xs">
									<span className="font-medium">Error: </span>
									<span className="font-mono">{testResult.message}</span>
								</div>
							)}
						</div>
					)}

					{selectedRequestTypes.length !== 1 && field.value?.trim() && (
						<p className="text-amber-600 dark:text-amber-400 text-xs">
							Live preview is available only when exactly one request type is selected.
						</p>
					)}

					<FormMessage />
				</FormItem>
			)}
		/>
	);
}
