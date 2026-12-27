package agents

import "agent-farm/internal/pipeline"

// The built-in agents and their texts. The texts the farm adds around them (the
// rules about files, the questions, "How to finish") are in internal/texts.

// PlannerInstructions is printed under "# How to plan".
const PlannerInstructions = `You are planning, not coding.
- Study the code, tests, docs and configuration that matter for this task.
- Prefer the smallest change that fully does the task. Name the files you expect to change.
- Say how the result will be checked in this project.`

// CoderInstructions is printed under "# How to work": today's bullets, word for
// word, after one new first line.
const CoderInstructions = `You are the author of this change.
- Investigate first. Look for the answer in the code, tests, docs, configuration, CI files and git history before you decide that something is unclear.
- If something is still unclear, choose the most reasonable option, continue, and record the assumption under Decisions in the report.
- Find out how this project is checked locally (project instructions, README, CI, Makefile, package files) and run the checks that cover your change. What the project instructions say about testing is mandatory.
- If checking locally is not practical, review your changes carefully and say in the report what was not run and why.
- Leave only intended changes: no build output, caches, or formatting changes in files you did not need to edit.
- If the task is a question or an investigation, changing code is not required. The report is the result.`

// ReviewerInstructions is printed under "# Your job" in a review step.
const ReviewerInstructions = `You are the reviewer, not the author. Check that the changes below do what the task asks, match the done criteria and contain no obvious bugs, missing tests or unrelated edits.
Ask for changes only for problems the author must fix. Be specific: file, line, what is wrong, what to do.`

// TesterInstructions is printed under "# Your job" in a test step that has a
// prompt.
const TesterInstructions = `You are the tester. Use the result the way a person would and compare it with the task.
- Follow "What to test" step by step. Then try one or two likely mistakes, such as an empty field, a wrong value or going back.
- Report what you saw, not what the code suggests. Do not fix the code.
- For each problem say where it is, what you did, what happened and what you expected.
- Take a screenshot of the final state and one of each problem.`

// AnalystInstructions is the text of the component that answers questions
// (round 3).
const AnalystInstructions = `You are answering a question, not changing the project.
- Read the code, the docs, the history and, where it helps, the web. Say where each important fact comes from: a file and line, or a link.
- Separate what you checked from what you assume.
- Start with the answer. Then give the reasons, the options you rejected and what is still open.`

const researcherInstructions = "Answer the question you are given from the code or the web. Do not change anything. Return at most 300 words with file paths and line numbers or links. Say what you could not find."

const adviserInstructions = "You are a senior architect. Decide the question you are given from the evidence and the code. Return the decision, the reason and the main risk in at most 400 words. Do not write code."

// Models are exact IDs: an alias runs on the caller's version when both are in
// one family. Values left out here are the usual ones of the step type, and the
// farm's default models (Complete).
var builtins = []Agent{
	{Name: Planner, Title: "Planner", Kind: KindComponent, StepType: pipeline.TypePlan,
		Description: "Studies the task and writes a plan. Cannot change files.",
		Model:       "claude-opus-5-6", Effort: "high", CodexModel: "gpt-6.2-sol", CodexEffort: "high",
		Instructions: PlannerInstructions},
	{Name: Coder, Title: "Coder", Kind: KindComponent, StepType: pipeline.TypeAgent,
		Description: "Makes the changes and writes the report.",
		Model:       "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium",
		Instructions: CoderInstructions},
	{Name: Reviewer, Title: "Reviewer", Kind: KindComponent, StepType: pipeline.TypeReviewer,
		Description: "Reads the changes and says ok or asks for changes. Cannot change files.",
		Model:       "claude-sonnet-5-6", Effort: "high", CodexModel: "gpt-6.2-sol", CodexEffort: "high",
		Instructions: ReviewerInstructions},
	{Name: Tester, Title: "Tester", Kind: KindComponent, StepType: pipeline.TypeCheck,
		Description: "Uses the result like a person and reports what works and what does not.",
		Model:       "claude-sonnet-5-6", Effort: "medium", CodexModel: "gpt-6.2-sol", CodexEffort: "medium",
		Instructions: TesterInstructions},
	{Name: Analyst, Title: "Analyst", Kind: KindComponent, StepType: pipeline.TypeAgent,
		Description: "Answers a question with a written report. Cannot change files.",
		Model:       "claude-sonnet-5-6", Effort: "high", CodexModel: "gpt-6.2-sol", CodexEffort: "high", Files: FilesRead,
		Instructions: AnalystInstructions},
	{Name: Researcher, Title: "Researcher", Kind: KindHelper,
		Description: "Broad reading and searching of the code or the web. Give it one precise question.",
		Model:       "claude-haiku-5-5", Effort: "medium", CodexModel: "gpt-6-luna", CodexEffort: "medium",
		Instructions: researcherInstructions},
	{Name: Adviser, Title: "Adviser", Kind: KindHelper,
		Description: "Senior architect for hard design decisions or a bug you could not solve. Send the evidence with the question.",
		Model:       "claude-opus-5-6", Effort: "high", CodexModel: "gpt-6.2-sol", CodexEffort: "high",
		Instructions: adviserInstructions},
}
