/**
 * Ties src/api/types.ts to the Go DTOs. The Go tests write the golden files
 * in backend/internal/api/dto/testdata; this file imports them and checks, at
 * type level (so `npm run typecheck` fails on drift):
 *   - every key path and value kind in a fixture exists in the TS type, and
 *   - every key path and value kind of the TS type exists in the fixture.
 * Run `cd backend && go test ./internal/api/dto -update` after changing a DTO.
 * The main fixtures are fully populated (no nulls, no empty lists) on purpose; the others show one empty case each.
 */
import approveRequest from '../../../backend/internal/api/dto/testdata/approve_request.json'
import createProject from '../../../backend/internal/api/dto/testdata/create_project_request.json'
import createTask from '../../../backend/internal/api/dto/testdata/create_task_request.json'
import errorBody from '../../../backend/internal/api/dto/testdata/error.json'
import hintLog from '../../../backend/internal/api/dto/testdata/hint_log.json'
import hintTask from '../../../backend/internal/api/dto/testdata/hint_task.json'
import loginRequest from '../../../backend/internal/api/dto/testdata/login_request.json'
import overview from '../../../backend/internal/api/dto/testdata/overview.json'
import passwordRequest from '../../../backend/internal/api/dto/testdata/password_request.json'
import pipeline from '../../../backend/internal/api/dto/testdata/pipeline.json'
import pipelineCreate from '../../../backend/internal/api/dto/testdata/pipeline_create.json'
import pipelineUpdate from '../../../backend/internal/api/dto/testdata/pipeline_update.json'
import previewRequest from '../../../backend/internal/api/dto/testdata/preview_request.json'
import previewResponse from '../../../backend/internal/api/dto/testdata/preview_response.json'
import project from '../../../backend/internal/api/dto/testdata/project.json'
import projectPatch from '../../../backend/internal/api/dto/testdata/project_patch.json'
import repoCheckRequest from '../../../backend/internal/api/dto/testdata/repo_check_request.json'
import repoCheckResponse from '../../../backend/internal/api/dto/testdata/repo_check_response.json'
import repositoryInput from '../../../backend/internal/api/dto/testdata/repository_input.json'
import repositoryPatch from '../../../backend/internal/api/dto/testdata/repository_patch.json'
import secretLogRow from '../../../backend/internal/api/dto/testdata/secret_log_row.json'
import secretValue from '../../../backend/internal/api/dto/testdata/secret_value.json'
import session from '../../../backend/internal/api/dto/testdata/session.json'
import sessionSignedOut from '../../../backend/internal/api/dto/testdata/session_signed_out.json'
import setupRequest from '../../../backend/internal/api/dto/testdata/setup_request.json'
import taskDetail from '../../../backend/internal/api/dto/testdata/task_detail.json'
import taskDiff from '../../../backend/internal/api/dto/testdata/task_diff.json'
import taskList from '../../../backend/internal/api/dto/testdata/task_list.json'
import textRequest from '../../../backend/internal/api/dto/testdata/text_request.json'
import validateRequest from '../../../backend/internal/api/dto/testdata/validate_request.json'
import validateErrors from '../../../backend/internal/api/dto/testdata/validate_response_errors.json'
import validateOk from '../../../backend/internal/api/dto/testdata/validate_response_ok.json'
import worker from '../../../backend/internal/api/dto/testdata/worker.json'
import retryRequest from '../../../backend/internal/api/dto/testdata/retry_request.json'
import workerLostRequest from '../../../backend/internal/api/dto/testdata/worker_lost_request.json'
import workerLocalModelInput from '../../../backend/internal/api/dto/testdata/worker_local_model_input.json'
import alertsRead from '../../../backend/internal/api/dto/testdata/alerts_read.json'
import workerPatch from '../../../backend/internal/api/dto/testdata/worker_patch.json'
import workerTokenCreated from '../../../backend/internal/api/dto/testdata/worker_token_created.json'
import workerTokenStatus from '../../../backend/internal/api/dto/testdata/worker_token_status.json'
import llmNode from '../../../backend/internal/api/dto/testdata/llm_node.json'
import service from '../../../backend/internal/api/dto/testdata/service.json'
import serviceStarted from '../../../backend/internal/api/dto/testdata/service_started.json'
import serviceInput from '../../../backend/internal/api/dto/testdata/service_input.json'
import serviceInputStarted from '../../../backend/internal/api/dto/testdata/service_input_started.json'
import projectServices from '../../../backend/internal/api/dto/testdata/project_services.json'
import projectServicesEmpty from '../../../backend/internal/api/dto/testdata/project_services_empty.json'
import workerServiceNames from '../../../backend/internal/api/dto/testdata/worker_service_names.json'
import servicePreset from '../../../backend/internal/api/dto/testdata/service_preset.json'
import llmNodeNew from '../../../backend/internal/api/dto/testdata/llm_node_new.json'
import llmModelsInput from '../../../backend/internal/api/dto/testdata/llm_models_input.json'
import llmNodePatch from '../../../backend/internal/api/dto/testdata/llm_node_patch.json'
import llmTokenCreated from '../../../backend/internal/api/dto/testdata/llm_token_created.json'
import llmTokenStatus from '../../../backend/internal/api/dto/testdata/llm_token_status.json'
import llmTokenStatusWaiting from '../../../backend/internal/api/dto/testdata/llm_token_status_waiting.json'
import llmLoadRequest from '../../../backend/internal/api/dto/testdata/llm_load_request.json'
import llmLoadRequestContext from '../../../backend/internal/api/dto/testdata/llm_load_request_context.json'
import llmModelContextInput from '../../../backend/internal/api/dto/testdata/llm_model_context_input.json'
import llmModelContextInputClear from '../../../backend/internal/api/dto/testdata/llm_model_context_input_clear.json'
import llmUnloadRequest from '../../../backend/internal/api/dto/testdata/llm_unload_request.json'
import answerRequestAnswers from '../../../backend/internal/api/dto/testdata/answer_request_answers.json'
import answerRequestText from '../../../backend/internal/api/dto/testdata/answer_request_text.json'
import artifact from '../../../backend/internal/api/dto/testdata/artifact.json'
import gitAccount from '../../../backend/internal/api/dto/testdata/git_account.json'
import gitAccountCreate from '../../../backend/internal/api/dto/testdata/git_account_create.json'
import gitAccountError from '../../../backend/internal/api/dto/testdata/git_account_error.json'
import gitAccountPatch from '../../../backend/internal/api/dto/testdata/git_account_patch.json'
import gitRepo from '../../../backend/internal/api/dto/testdata/git_repo.json'
import gitRepoUnknownPush from '../../../backend/internal/api/dto/testdata/git_repo_unknown_push.json'
import question from '../../../backend/internal/api/dto/testdata/question.json'
import questionMinimal from '../../../backend/internal/api/dto/testdata/question_minimal.json'
import repoCheckResponseUnsure from '../../../backend/internal/api/dto/testdata/repo_check_response_unsure.json'
import report from '../../../backend/internal/api/dto/testdata/report.json'
import repositoryInputNoAccount from '../../../backend/internal/api/dto/testdata/repository_input_no_account.json'
import skill from '../../../backend/internal/api/dto/testdata/skill.json'
import skillInfo from '../../../backend/internal/api/dto/testdata/skill_info.json'
import skillInput from '../../../backend/internal/api/dto/testdata/skill_input.json'
import workerUpdateRequired from '../../../backend/internal/api/dto/testdata/worker_update_required.json'
import taskRef from '../../../backend/internal/api/dto/testdata/task_ref.json'
import modelInfoAlias from '../../../backend/internal/api/dto/testdata/model_info_alias.json'
import modelInfo from '../../../backend/internal/api/dto/testdata/model_info.json'
import agent from '../../../backend/internal/api/dto/testdata/agent.json'
import agentFull from '../../../backend/internal/api/dto/testdata/agent_full.json'
import agentInput from '../../../backend/internal/api/dto/testdata/agent_input.json'
import fact from '../../../backend/internal/api/dto/testdata/fact.json'
import factByUser from '../../../backend/internal/api/dto/testdata/fact_by_user.json'
import factInput from '../../../backend/internal/api/dto/testdata/fact_input.json'
import memory from '../../../backend/internal/api/dto/testdata/memory.json'
import memoryEmpty from '../../../backend/internal/api/dto/testdata/memory_empty.json'
import proposal from '../../../backend/internal/api/dto/testdata/proposal.json'
import proposalFull from '../../../backend/internal/api/dto/testdata/proposal_full.json'
import proposalAgent from '../../../backend/internal/api/dto/testdata/proposal_agent.json'
import proposalApprove from '../../../backend/internal/api/dto/testdata/proposal_approve.json'
import proposalApproveEmpty from '../../../backend/internal/api/dto/testdata/proposal_approve_empty.json'
import proposalImport from '../../../backend/internal/api/dto/testdata/proposal_import.json'
import proposalImportResult from '../../../backend/internal/api/dto/testdata/proposal_import_result.json'
import projectAction from '../../../backend/internal/api/dto/testdata/project_action.json'
import projectActionIdle from '../../../backend/internal/api/dto/testdata/project_action_idle.json'
import projectCache from '../../../backend/internal/api/dto/testdata/project_cache.json'
import projectCacheUpdate from '../../../backend/internal/api/dto/testdata/project_cache_update.json'
import cacheClear from '../../../backend/internal/api/dto/testdata/cache_clear.json'
import cacheClearAll from '../../../backend/internal/api/dto/testdata/cache_clear_all.json'
import workerStorage from '../../../backend/internal/api/dto/testdata/worker_storage.json'
import workerStorageUpdate from '../../../backend/internal/api/dto/testdata/worker_storage_update.json'
import storageClear from '../../../backend/internal/api/dto/testdata/storage_clear.json'
import actionStart from '../../../backend/internal/api/dto/testdata/action_start.json'
import promptPreviewRequest from '../../../backend/internal/api/dto/testdata/prompt_preview_request.json'
import promptPreview from '../../../backend/internal/api/dto/testdata/prompt_preview.json'
import skillInputOffer from '../../../backend/internal/api/dto/testdata/skill_input_offer.json'
import editRequest from '../../../backend/internal/api/dto/testdata/edit_request.json'
import editResponse from '../../../backend/internal/api/dto/testdata/edit_response.json'
import editResponseErrors from '../../../backend/internal/api/dto/testdata/edit_response_errors.json'
import workerOutdated from '../../../backend/internal/api/dto/testdata/worker_outdated.json'
import createTaskDefaultFacts from '../../../backend/internal/api/dto/testdata/create_task_request_default_facts.json'
import agentComponent from '../../../backend/internal/api/dto/testdata/agent_component.json'
import agentComponentProject from '../../../backend/internal/api/dto/testdata/agent_component_project.json'
import agentEnabled from '../../../backend/internal/api/dto/testdata/agent_enabled.json'
import agentInputInherited from '../../../backend/internal/api/dto/testdata/agent_input_inherited.json'
import agentInputOnlyTask from '../../../backend/internal/api/dto/testdata/agent_input_only_task.json'
import agentConvertMd from '../../../backend/internal/api/dto/testdata/agent_convert_md.json'
import agentConvertInput from '../../../backend/internal/api/dto/testdata/agent_convert_input.json'
import agentConvertedErrors from '../../../backend/internal/api/dto/testdata/agent_converted_errors.json'
import agentConvertedComponent from '../../../backend/internal/api/dto/testdata/agent_converted_component.json'
import agentConvertedHelper from '../../../backend/internal/api/dto/testdata/agent_converted_helper.json'
import sharedText from '../../../backend/internal/api/dto/testdata/shared_text.json'
import sharedTextOutdated from '../../../backend/internal/api/dto/testdata/shared_text_outdated.json'
import sharedTextInput from '../../../backend/internal/api/dto/testdata/shared_text_input.json'
import farmFilesPlan from '../../../backend/internal/api/dto/testdata/farm_files_plan.json'
import farmFilesPlanErrors from '../../../backend/internal/api/dto/testdata/farm_files_plan_errors.json'
import farmFilesRepository from '../../../backend/internal/api/dto/testdata/farm_files_repository.json'
import farmFilesApply from '../../../backend/internal/api/dto/testdata/farm_files_apply.json'
import farmFilesApplied from '../../../backend/internal/api/dto/testdata/farm_files_applied.json'
import validateRuleErrors from '../../../backend/internal/api/dto/testdata/validate_response_rule_errors.json'
import editRuleErrors from '../../../backend/internal/api/dto/testdata/edit_response_rule_errors.json'
import approveRequestNoChanges from '../../../backend/internal/api/dto/testdata/approve_request_no_changes.json'
import actionStartAnyWorker from '../../../backend/internal/api/dto/testdata/action_start_any_worker.json'
import promptPreviewRequestDraft from '../../../backend/internal/api/dto/testdata/prompt_preview_request_draft.json'
import commitAuthors from '../../../backend/internal/api/dto/testdata/commit_authors.json'
import commitAuthorsEmpty from '../../../backend/internal/api/dto/testdata/commit_authors_empty.json'
import commitAuthorCreate from '../../../backend/internal/api/dto/testdata/commit_author_create.json'
import prText from '../../../backend/internal/api/dto/testdata/pr_text.json'
import prTextGenerated from '../../../backend/internal/api/dto/testdata/pr_text_generated.json'
import prTextUpdate from '../../../backend/internal/api/dto/testdata/pr_text_update.json'
import prTextUpdateAuthorOnly from '../../../backend/internal/api/dto/testdata/pr_text_update_author_only.json'
import type * as T from './types'

type Leaf<V> = V extends string
  ? 'string'
  : V extends number
    ? 'number'
    : V extends boolean
      ? 'boolean'
      : V extends readonly unknown[]
        ? 'array'
        : V extends object
          ? 'object'
          : never

type Paths<V, P extends string = ''> = V extends readonly (infer U)[]
  ? `${P}[]:${Leaf<NonNullable<U>>}` | Paths<NonNullable<U>, `${P}[]`>
  : V extends object
    ? {
        [K in keyof V & string]-?: `${P}.${K}:${Leaf<NonNullable<V[K]>>}` | Paths<NonNullable<V[K]>, `${P}.${K}`>
      }[keyof V & string]
    : never

/** `true` when both shapes have exactly the same paths, else the differences. */
type Same<Ts, Fixture> = [Exclude<Paths<Ts>, Paths<Fixture>>, Exclude<Paths<Fixture>, Paths<Ts>>] extends [never, never]
  ? true
  : { onlyInTypeScript: Exclude<Paths<Ts>, Paths<Fixture>>; onlyInGoFixture: Exclude<Paths<Fixture>, Paths<Ts>> }

/** Compiles only when the two shapes match. Usage: same<T.X>()(fixture). */
function same<Ts>() {
  return <F>(_fixture: F, ..._proof: Same<Ts, F> extends true ? [] : [Same<Ts, F>]): void => {}
}

/** An AgentInput of a component: its tool list is empty, so the kind of the entries is checked elsewhere. */
type NoTools = Omit<T.AgentInput, 'tools'>
function noTools<F extends { tools: unknown[] }>(fixture: F, ...proof: Same<NoTools, Omit<F, 'tools'>> extends true ? [] : [Same<NoTools, Omit<F, 'tools'>>]): void {
  expect(fixture.tools).toEqual([])
  expect(proof).toEqual([])
}

describe('Go DTO golden files match the TypeScript types', () => {
  it('session, account and errors', () => {
    same<T.SessionResponse>()(session)
    same<Omit<T.SessionResponse, 'user'>>()(sessionSignedOut as Omit<typeof sessionSignedOut, 'user'>)
    expect(sessionSignedOut.user).toBeNull()
    same<T.SetupRequest>()(setupRequest)
    same<T.LoginRequest>()(loginRequest)
    same<T.PasswordRequest>()(passwordRequest)
    // `fields` is a free-form map, so only its presence is compared
    same<Omit<T.ErrorBody, 'fields'>>()(errorBody as Omit<typeof errorBody, 'fields'>)
    expect(errorBody.fields).toEqual({ name: 'Required' })
  })

  it('overview, tasks, preview and diff', () => {
    same<T.Overview>()(overview)
    same<T.TaskList>()(taskList)
    same<T.TaskDetail>()(taskDetail)
    same<T.CreateTaskRequest>()(createTask)
    same<T.PreviewRequest>()(previewRequest)
    same<T.PreviewResponse>()(previewResponse)
    same<T.ApproveRequest>()(approveRequest)
    same<T.TextRequest>()(textRequest)
    same<T.WorkerLostRequest>()(workerLostRequest)
    same<T.RetryRequest>()(retryRequest)
    same<T.TaskDiff>()(taskDiff)
  })

  it('round 1: questions, answers, reports and screenshots', () => {
    same<T.Question>()(question)
    same<T.Report>()(report)
    same<T.Artifact>()(artifact)
    // exactly one of the two fields is sent
    same<Pick<T.AnswerRequest, 'text'>>()(answerRequestText)
    same<Pick<T.AnswerRequest, 'answers'>>()(answerRequestAnswers)
    // the empty forms: no options, nothing recommended
    expect(questionMinimal).toEqual({ title: 'How long?', details: '', options: [], recommended: null })
    const q: T.Question = questionMinimal
    expect(q.recommended).toBeNull()
  })

  it('projects, secrets and pipelines', () => {
    same<T.Project>()(project)
    same<T.CreateProjectRequest>()(createProject)
    same<T.ProjectPatch>()(projectPatch)
    same<T.RepositoryInput>()(repositoryInput)
    same<T.RepositoryPatch>()(repositoryPatch)
    same<T.RepoCheckRequest>()(repoCheckRequest)
    same<T.RepoCheckResponse>()(repoCheckResponse)
    same<T.SecretValue>()(secretValue)
    same<T.SecretLogRow>()(secretLogRow)
    same<T.Pipeline>()(pipeline)
    same<T.PipelineCreate>()(pipelineCreate)
    same<T.PipelineUpdate>()(pipelineUpdate)
    same<T.ValidateRequest>()(validateRequest)
    same<Omit<T.SkillInfo, 'source_task'>>()(skillInfo as Omit<typeof skillInfo, 'source_task'>)
    expect(skillInfo.source_task).toBeNull()
    same<T.Skill>()(skill)
    same<T.SkillInput>()(skillInputOffer)
    same<Pick<T.SkillInput, 'body'>>()(skillInput)
    expect(repositoryInputNoAccount.git_account_id).toBeNull()
    expect(repoCheckResponseUnsure.can_write).toBeNull()
    // the ok response has `errors: []` and a warning; the error response has `spec: null`
    same<Omit<T.ValidateResponse, 'errors'>>()(validateOk as Omit<typeof validateOk, 'errors'>)
    same<Omit<T.ValidateResponse, 'spec' | 'ranges' | 'warnings'>>()(validateErrors as Omit<typeof validateErrors, 'spec' | 'ranges' | 'warnings'>)
    expect(validateErrors.warnings).toEqual([])
    expect(validateErrors.ranges).toEqual([])
    expect(validateOk.ranges[0]).toEqual({ id: 'code', index: 0, start: 4, end: 4 })
    expect(validateOk.errors).toEqual([])
    expect(validateErrors.spec).toBeNull()
  })

  it('round 2: the check step, suggestions, memory, agents, models, project functions and prompts', () => {
    same<T.TaskRef>()(taskRef)
    // an alias has alias_of set; a normal model has null
    same<T.ModelInfo>()(modelInfoAlias)
    expect(modelInfo.alias_of).toBeNull()
    same<T.Agent>()(agentFull)
    expect(agent.source_task).toBeNull()
    expect(agent.updated_at).toBeNull()
    noTools(agentInput)
    same<Pick<T.AgentInput, 'tools'>>()({ tools: agentInputOnlyTask.tools })
    same<T.Fact>()(fact)
    expect(factByUser.task).toBeNull()
    same<T.FactInput>()(factInput)
    same<T.Memory>()(memory)
    expect(memoryEmpty).toEqual({ rules: '', facts: [], facts_total: 0, summaries: [], summaries_total: 0, files: [] })
    same<T.Proposal>()(proposalFull)
    // the other kinds have an empty meta and no fact to update
    expect(proposal.meta).toEqual({})
    const empty: T.ProposalMeta = proposal.meta
    expect(empty.tools).toBeUndefined()
    expect(proposalAgent.updates).toBeNull()
    same<T.ProposalApprove>()(proposalApprove)
    expect(proposalApproveEmpty).toEqual({})
    same<T.ProposalImport>()(proposalImport)
    same<T.ProposalImportResult>()(proposalImportResult)
    same<T.ProjectAction>()(projectAction)
    expect(projectActionIdle.running_task).toBeNull()
    expect(projectActionIdle.last_task).toBeNull()
    same<T.ActionStart>()(actionStart)
    same<T.ProjectCache>()(projectCache)
    expect(projectCacheUpdate.workers[0]!.reported_at).toBeNull()
    same<T.CacheClear>()(cacheClear)
    expect(cacheClearAll.worker_id).toBeNull()
    same<T.WorkerStorage>()(workerStorage)
    expect(workerStorageUpdate.items).toEqual([])
    same<T.StorageClear>()(storageClear)
    // the plain request has no draft, the one of an open editor has
    same<Omit<T.PromptPreviewRequest, 'draft'>>()(promptPreviewRequest as Omit<typeof promptPreviewRequest, 'draft'>)
    expect(promptPreviewRequest.draft).toBeNull()
    noTools(promptPreviewRequestDraft.draft)
    same<T.PromptPreview>()(promptPreview)
    same<Omit<T.EditRequest, never>>()(editRequest)
    same<Omit<T.EditResponse, 'errors'>>()(editResponse as Omit<typeof editResponse, 'errors'>)
    same<Omit<T.EditResponse, 'spec' | 'ranges' | 'warnings'>>()(editResponseErrors as Omit<typeof editResponseErrors, 'spec' | 'ranges' | 'warnings'>)
    expect(editResponseErrors.spec).toBeNull()
    expect(createTaskDefaultFacts.suggest_facts).toBeNull()
    expect(workerOutdated.outdated).toBe(true)
    expect(workerOutdated.update_required).toBe(false)
    expect(workerOutdated.outdated_text).toContain('special file rights')
  })

  it('round 3: components, the file of an agent and its conversion', () => {
    expect(agentComponent).toMatchObject({ kind: 'component', step_type: 'agent', files: 'keep', asks: 'unless_planned', enabled: true, changed_in: ['payments'] })
    expect(agentComponentProject).toMatchObject({ enabled: false, receives: [], changed: ['model', 'receives', 'instructions'], replaces: 'farm' })
    same<T.AgentEnabled>()(agentEnabled)
    // null = as the level below, [] = only the task
    expect(agentInputInherited.receives).toBeNull()
    expect(agentInputOnlyTask.receives).toEqual([])
    same<Pick<T.AgentConvert, 'name' | 'project_id' | 'md'>>()(agentConvertMd)
    same<Pick<T.AgentConvert, 'name' | 'project_id'>>()({ name: agentConvertInput.name, project_id: agentConvertInput.project_id })
    noTools(agentConvertInput.input)
    same<Pick<T.AgentConverted, 'ok' | 'md' | 'errors'>>()({ ok: agentConvertedErrors.ok, md: agentConvertedErrors.md, errors: agentConvertedErrors.errors })
    expect(agentConvertedErrors).toMatchObject({ input: null, claude: null, codex: null, notes: [] })
    noTools(agentConvertedComponent.input)
    same<Pick<T.AgentConverted, 'notes'>>()({ notes: agentConvertedComponent.notes })
    expect(agentConvertedComponent).toMatchObject({ ok: true, claude: null, codex: null })
    same<T.AgentFile>()(agentConvertedHelper.codex)
    expect(Object.keys(agentConvertedHelper).sort()).toEqual(['claude', 'codex', 'errors', 'input', 'md', 'notes', 'ok'])
  })

  it('round 3: shared texts and farm files', () => {
    same<T.SharedText>()(sharedTextOutdated)
    expect(sharedText).toMatchObject({ changed: false, missing: [] })
    same<T.SharedTextInput>()(sharedTextInput)
    same<Omit<T.FarmFilesPlan, 'errors'>>()(farmFilesPlan as Omit<typeof farmFilesPlan, 'errors'>)
    same<Pick<T.FarmFilesPlan, 'source' | 'errors' | 'state'>>()({ source: farmFilesPlanErrors.source, errors: farmFilesPlanErrors.errors, state: farmFilesPlanErrors.state })
    expect(farmFilesPlanErrors.items).toEqual([])
    expect(farmFilesPlan.items.map((i) => i.action)).toEqual(['change', 'add', 'same', 'remove'])
    same<T.FarmFilesRepository>()(farmFilesRepository)
    same<T.FarmFilesApply>()(farmFilesApply)
    same<T.FarmFilesApplied>()(farmFilesApplied)
  })

  it('round 3: a readable pipeline that breaks a rule has a spec, and small new cases', () => {
    same<Omit<T.ValidateResponse, 'warnings'>>()(validateRuleErrors as Omit<typeof validateRuleErrors, 'warnings'>)
    same<Omit<T.EditResponse, 'warnings'>>()(editRuleErrors as Omit<typeof editRuleErrors, 'warnings'>)
    expect(validateRuleErrors.ok).toBe(false)
    expect(validateRuleErrors.errors[0]).toMatchObject({ step: 'review', field: 'profile', line: 5 })
    expect(approveRequestNoChanges.patch_sha256).toBe('')
    expect(actionStartAnyWorker.worker_id).toBeNull()
  })

  it('workers and live updates', () => {
    same<T.Worker>()(worker)
    same<T.AlertsRead>()(alertsRead)
    same<T.WorkerPatch>()(workerPatch)
    same<T.WorkerLocalModelInput>()(workerLocalModelInput)
    expect(worker.instructions.map((i) => i.state)).toEqual(['done', 'failed', 'pending'])
    expect(workerUpdateRequired.instructions).toEqual([])
    expect(workerUpdateRequired.can_install).toBe(false)
    expect(workerUpdateRequired.update_required).toBe(true)
    expect(workerUpdateRequired.slots_fit).toBeNull()
    same<T.GitAccount>()(gitAccount)
    same<T.GitAccountCreate>()(gitAccountCreate)
    same<T.GitAccountPatch>()(gitAccountPatch)
    same<T.GitRepo>()(gitRepo)
    same<T.CommitAuthors>()(commitAuthors)
    same<T.CommitAuthorCreate>()(commitAuthorCreate)
    same<T.PRText>()(prText)
    same<T.PRTextUpdate>()(prTextUpdate)
    expect(commitAuthorsEmpty.authors).toEqual([])
    expect(prTextGenerated.author_id).toBeNull()
    expect(prTextUpdateAuthorOnly.text).toBeNull()
    expect(gitAccountError.checked_at).toBeNull()
    expect(gitRepoUnknownPush.can_push).toBeNull()
    same<T.WorkerTokenCreated>()(workerTokenCreated)
    same<T.WorkerTokenStatus>()(workerTokenStatus)
    same<T.SseEvents['task']>()(hintTask)
    same<T.SseEvents['log']>()(hintLog)
  })

  it('LLM nodes', () => {
    same<T.LlmNode>()(llmNode)
    expect(llmNodeNew.host).toBe('')
    expect(llmNodeNew.host_kind).toBe('')
    expect(llmNodeNew.can).toEqual({ installed: false, load: false, unload: false, memory: false, context: false })
    expect(llmNodeNew.last_seen_at).toBeNull()
    expect(llmNodeNew.loaded).toEqual([])
    expect(llmNodeNew.command).toBeNull()
    same<T.LlmNodePatch>()(llmNodePatch)
    same<T.LlmModelsInput>()(llmModelsInput)
    expect(llmNodeNew.models).toEqual([])
    expect(llmNodeNew.held_by).toBeNull()
    expect(llmNode.held_by?.task_id).toBe(128)
    same<T.LlmTokenCreated>()(llmTokenCreated)
    same<T.LlmTokenStatus>()(llmTokenStatus)
    expect(llmTokenStatusWaiting.node).toBeNull()
    same<T.LlmLoadRequest>()(llmLoadRequest)
    same<T.LlmLoadRequest>()(llmLoadRequestContext)
    same<{ model: string; context: number }>()(llmModelContextInput)
    same<{ model: string; context: null }>()(llmModelContextInputClear)
    const asInputs: T.LlmModelContextInput[] = [llmModelContextInput, llmModelContextInputClear] // assignable to the type of the page
    expect(asInputs).toHaveLength(2)
    expect(llmModelContextInputClear.context).toBeNull()
    expect(llmLoadRequest.context).toBe(0)
    same<T.LlmUnloadRequest>()(llmUnloadRequest)
    expect(llmNodeNew.vram_used_gb).toBeNull()
  })

  it('services', () => {
    same<T.Service>()(service)
    const startedService: T.Service = { ...serviceStarted, type: 'started' } // empty lists: assignable, not checked for shape
    expect(startedService.fields).toEqual([])
    same<T.ServiceInput>()(serviceInput)
    const startedInput: T.ServiceInput = { ...serviceInputStarted, type: 'started' }
    expect(startedInput.fields).toEqual([])
    same<T.ProjectServices>()(projectServices)
    expect(projectServicesEmpty).toEqual({ own: [], from_workers: [], problems: [] })
    same<T.WorkerServiceNames>()(workerServiceNames)
    same<T.ServicePreset>()(servicePreset)
    // a secret never carries its value
    expect(service.fields.filter((f) => f.secret).every((f) => f.value === '' && f.has_value)).toBe(true)
    expect(serviceStarted.used_by).toEqual([])
    const code: T.EligibilityCode = 'missing_service'
    expect(code).toBe('missing_service')
  })

  it('the checker itself rejects drift', () => {
    // @ts-expect-error a field missing from the fixture must fail to compile
    same<{ a: string; b: number }>()({ a: 'x' })
    // @ts-expect-error a field missing from the type must fail to compile
    same<{ a: string }>()({ a: 'x', extra: 1 })
    // @ts-expect-error a wrong value kind must fail to compile
    same<{ a: string }>()({ a: 1 })
  })
})
