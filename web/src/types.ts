export type Provider = keyof typeof providers;
export const providers = {codex: 'Codex CLI', gemini: 'Gemini CLI', dsh: 'DeepSeek Harness', opencode: 'OpenCode'};
export type Session = {initialized: boolean; authenticated: boolean; has_passkey: boolean};
export type Task = {id: string; title: string; goal: string; harness: Provider; mode: 'single' | 'dynamic' | 'sop'; workflow_id?: string; status: string; updated_at: number};
export type Approval = {id: string; task_id: string; summary: string; kind?: string};
export type Metrics = {limit: number; active: number; waiting: number; available_bytes: number; low_memory: boolean};
export type LiveItem = {id: number; event: {type: string; text?: string; run_id: string; payload?: Record<string, unknown>}};
export type Probe = {id: Provider; installed: boolean; version: string; auth_state: string; detail?: string};
export type Challenge = {auth_session_id: string; mode?: string; url?: string; user_code?: string; instructions: string; needs_input: boolean; status: string};
export type FileEntry = {path: string; size: number};
export type Channel = {id: string; enabled: boolean; configured: boolean; events: string[]};
export type Audit = {id: number; actor: string; event: string; target: string; created_at: number; ip: string};
export const statuses: Record<string, string> = {DRAFT:'草稿',QUEUED:'排队中',RUNNING:'执行中',WAITING_APPROVAL:'待审批',VERIFYING:'审查中',READY_TO_DELIVER:'待交付',DELIVERING:'交付中',COMPLETED:'已完成',FAILED:'失败',CANCELLED:'已取消'};
export const isActive = (task: Task) => ['QUEUED','RUNNING','WAITING_APPROVAL','VERIFYING'].includes(task.status);

export type Device = {id:string; name:string; os:string; online:boolean; last_seen_at:number; revoked_at?:number};
export type Role = {id:string; name:string; harness_id:Provider; model:string; system_prompt:string; permission_policy:string; timeout_sec:number};
export type Workflow = {id:string; name:string; description:string; yaml:string};
