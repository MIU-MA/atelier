import {useEffect, useMemo, useState, type FormEvent} from 'react';
import {api, errorText, uploadFile} from './api';
import {Dialog, Notice} from './components';
import {DeliverModal, TimelineContent} from './phase2';
import {PixelAvatar, PixelIcon, PixelSelect} from './pixel';
import {isActive, providers, statuses, type Approval, type FileEntry, type LiveItem, type Task, type Workflow} from './types';

type Areas = Record<'input'|'work'|'output',FileEntry[]>;
const names = {input:'输入 input/',work:'工坊 work/',output:'交付 output/'};
const modeLabels: Record<Task['mode'], string> = {single: '单 CLI', dynamic: 'C-1 动态', sop: 'C-2 SOP'};
type Filter = 'all' | 'active' | 'ready';

function useEvents(task: string) {
  const [live, setLive] = useState<{task: string; entries: LiveItem[]; state: string}>({task:'', entries:[], state:'连接中'});
  useEffect(() => {
    let closed = false, retry = 0, cursor = 0, wait = 0;
    let connection: WebSocket;
    const setState = (state: string) => setLive(prev => prev.task === task ? {...prev,state} : {task,entries:[],state});
    function connect() {
      setState('连接中');
      const proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
      connection = new WebSocket(proto + location.host + '/ws/ui?' + new URLSearchParams({task,after:String(cursor)}));
      connection.onopen = () => {retry = 0; setState('实时');};
      connection.onmessage = (e) => {
        const item: LiveItem = JSON.parse(e.data);
        if (item.id <= cursor) return;
        cursor = item.id;
        setLive(prev => ({task,state:'实时',entries:[...(prev.task === task ? prev.entries : []).slice(-249),item]}));
      };
      connection.onclose = () => {
        if (closed) return;
        setState('待机');
        wait = window.setTimeout(connect, Math.min(15000, 1200 * 2 ** retry++));
      };
    }
    connect();
    return () => {closed = true; window.clearTimeout(wait); connection?.close();};
  }, [task]);
  return live.task === task ? live : {entries:[],state:'连接中'};
}

export function TaskPage({tasks, current, select, approvals, refresh, onOpenDevices}: {
  tasks: Task[]; current?: Task; select: (id: string) => void; approvals: Approval[]; refresh: () => Promise<void>; onOpenDevices: () => void;
}) {
  const [creating,setCreating] = useState(false);
  const [filter,setFilter] = useState<Filter>('all');
  const [mode,setMode]=useState<Task['mode']>('single');
  const [workflows,setWorkflows]=useState<Workflow[]>([]);
  useEffect(()=>{ if(creating) void api<Workflow[]>('/workflows').then(setWorkflows).catch(e=>setError(errorText(e))); },[creating]);
  const [busy,setBusy] = useState(false);
  const [error,setError] = useState('');

  const visibleTasks = useMemo(() => {
    if (filter === 'active') return tasks.filter(isActive);
    if (filter === 'ready') return tasks.filter(t => ['READY_TO_DELIVER','COMPLETED','DELIVERING'].includes(t.status));
    return tasks;
  }, [tasks, filter]);

  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    setBusy(true);setError('');
    try {
      const task = await api<Task>('/tasks','POST',Object.fromEntries(form));
      await refresh();select(task.id);setCreating(false);
    } catch (e) {setError(errorText(e));} finally {setBusy(false);}
  }

  return <>
    <div className="work-grid">
      <aside className="panel task-rail">
        <div className="rail-head">
          <h2>任务列表</h2>
          <button className="button primary compact" onClick={() => {setError('');setMode('single');setCreating(true);}}>
            <PixelIcon name="plus" size={12}/>新建
          </button>
        </div>
        <div className="filter-pills" role="tablist" aria-label="任务筛选">
          {([['all','全部'],['active','进行中'],['ready','可交付']] as [Filter,string][]).map(([k,label]) => (
            <button key={k} type="button" className={filter === k ? 'pill active' : 'pill'} onClick={() => setFilter(k)}>{label}</button>
          ))}
        </div>
        <div className="task-list">
          {visibleTasks.length === 0 && <p className="muted empty-rail">当前筛选下没有任务。</p>}
          {visibleTasks.map(task => {
            const hasApproval = approvals.some(a => a.task_id === task.id);
            return (
              <button key={task.id} className={task.id === current?.id ? 'task-row selected' : 'task-row'} onClick={() => select(task.id)}>
                <PixelAvatar id={task.harness} size={28}/>
                <div className="task-row-body">
                  <strong>{task.title}</strong>
                  <div className="task-row-meta">
                    <span>{modeLabels[task.mode]}</span>
                    <span className={'mini-status ' + (hasApproval ? 'waiting_approval' : task.status.toLowerCase())}>
                      {hasApproval ? '待审批' : statuses[task.status]}
                    </span>
                  </div>
                </div>
              </button>
            );
          })}
        </div>
      </aside>

      {current ? (
        <TaskDetail key={current.id} task={current} approval={approvals.find(item => item.task_id === current.id)} refresh={refresh} onOpenDevices={onOpenDevices}/>
      ) : (
        <section className="panel empty">
          <PixelAvatar id="gemini" size={44}/>
          <h2>欢迎来到 Atelier 工坊</h2>
          <p>点击左侧「新建」创建任务，上传素材或从 Windows 电脑隔空拉取项目，交给多智能体接力完成。</p>
          <button className="button primary" onClick={() => {setError('');setMode('single');setCreating(true);}}>
            <PixelIcon name="plus" size={13}/>创建第一个任务
          </button>
        </section>
      )}
    </div>

    {creating && <Dialog label="新建任务" onClose={() => setCreating(false)}>
      <form className="form-stack" onSubmit={create}>
        <label>任务名称<input name="title" placeholder="例如：重构登录限流模块" maxLength={60} required autoFocus/></label>
        <label>执行模式
          <PixelSelect name="mode" value={mode} onChange={e=>setMode(e.target.value as Task['mode'])}>
            <option value="single">单 CLI 专注执行</option>
            <option value="dynamic">C-1 动态总管调度</option>
            <option value="sop">C-2 固定 YAML 工作流</option>
          </PixelSelect>
        </label>
        {mode==='sop' ? (
          <>
            <input type="hidden" name="harness" value="gemini"/>
            <label>工作流模板
              <PixelSelect name="workflow_id" required>
                <option value="">选择模板</option>
                {workflows.map(w=><option key={w.id} value={w.id}>{w.name}</option>)}
              </PixelSelect>
            </label>
          </>
        ) : (
          <label>{mode==='dynamic'?'总管 CLI':'执行工具'}
            <PixelSelect name="harness" key={mode} defaultValue={mode==='dynamic'?'gemini':'codex'}>
              {Object.entries(providers).map(([id,name])=><option key={id} value={id}>{name}</option>)}
            </PixelSelect>
          </label>
        )}
        <label>任务目标与要求<textarea name="goal" placeholder="说清楚要做什么、输入在哪、希望产出什么…" rows={4} maxLength={5000} required/></label>
        {error && <Notice error>{error}</Notice>}
        <div className="button-row">
          <button type="button" className="button" onClick={() => setCreating(false)}>取消</button>
          <button className="button primary" disabled={busy}>创建草稿</button>
        </div>
      </form>
    </Dialog>}
  </>;
}

type DetailTab = 'logs' | 'timeline' | 'files';

function TaskDetail({task, approval, refresh, onOpenDevices}: {task: Task; approval?: Approval; refresh: () => Promise<void>; onOpenDevices: () => void}) {
  const live = useEvents(task.id);
  const [sub,setSub] = useState<DetailTab>(() => task.mode !== 'single' && !isActive(task) ? 'timeline' : 'logs');
  const [files,setFiles] = useState<Areas>();
  const [error,setError] = useState('');
  const [busy,setBusy] = useState(false);
  const [progress,setProgress] = useState<number>();
  const [prompt,setPrompt] = useState('');
  const [resume,setResume] = useState(true);
  const [showFollowup,setShowFollowup] = useState(false);
  const [deliverOpen,setDeliverOpen] = useState(false);
  const base = '/tasks/' + task.id;
  const active = isActive(task);
  const canStart = task.status!=='DELIVERING' && (task.mode==='single' || ['DRAFT','FAILED'].includes(task.status));
  const canDeliver = task.status==='READY_TO_DELIVER' || task.status==='COMPLETED' || approval?.kind==='WORKFLOW';

  async function loadFiles() {setFiles(await api<Areas>(base + '/files'));}
  useEffect(() => {
    let current = true;
    if (!active) void api<Areas>(base + '/files').then(result => {if (current) setFiles(result);}).catch(() => {});
    return () => {current = false;};
  },[base,active]);

  const fileCount = files ? (files.input.length + files.work.length + files.output.length) : 0;

  async function action(run: () => Promise<void>) {
    setBusy(true);setError('');
    try {await run();} catch (e) {setError(errorText(e));} finally {setBusy(false);}
  }
  function startDirect() {
    void action(async () => {
      await api(base + '/start','POST',{prompt: '', resume: false});
      setSub('logs');
      await refresh();
    });
  }
  function startFollowup(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    void action(async () => {
      await api(base + '/start','POST',{prompt, resume});
      setPrompt(''); setShowFollowup(false); setSub('logs');
      await refresh();
    });
  }

  const transcript = useMemo(() => {
    const result: {id: number; type: string; run: string; text: string}[] = [];
    for (const {id,event} of live.entries) {
      const text = event.text || (event.type === 'completed' ? statuses[String(event.payload?.status)] : '');
      if (!text || event.type === 'permission_request') continue;
      const last = result.at(-1);
      if (last && event.type === 'message_chunk' && last.type === event.type && last.run === event.run_id) last.text += text;
      else result.push({id,run:event.run_id,type:event.type,text});
    }
    return result;
  },[live.entries]);

  return (
    <section className="panel stage-card" aria-label="任务工作区">
      {/* Compact Hero Header */}
      <div className="stage-hero">
        <div className="hero-head">
          <PixelAvatar id={task.harness} size={40}/>
          <div className="hero-meta">
            <div className="hero-badges">
              <span className="eyebrow">{providers[task.harness]} · {modeLabels[task.mode]}</span>
              <span className={'status ' + task.status.toLowerCase()}>{statuses[task.status]}</span>
            </div>
            <h2>{task.title}</h2>
          </div>
        </div>
        <div className="hero-actions">
          {active && approval?.kind !== 'WORKFLOW' && (
            <button className="button" disabled={busy} onClick={() => void action(async () => {await api(base + '/cancel','POST');await refresh();})}>停止执行</button>
          )}
          {!active && canStart && task.status === 'DRAFT' && (
            <button className="button primary" disabled={busy} onClick={startDirect}><PixelIcon name="bolt" size={13}/>开始执行</button>
          )}
          {!active && canStart && task.status !== 'DRAFT' && task.mode === 'single' && (
            <button className="button" disabled={busy} onClick={() => setShowFollowup(true)}>继续对话</button>
          )}
          {!active && canStart && task.status === 'FAILED' && task.mode !== 'single' && (
            <button className="button primary" disabled={busy} onClick={startDirect}>重试流程</button>
          )}
          {canDeliver && task.status !== 'DELIVERING' && (
            <button className="button primary" disabled={busy} onClick={() => setDeliverOpen(true)}>
              <PixelIcon name="devices" size={13}/>审阅并回传 Windows
            </button>
          )}
        </div>
      </div>

      <p className="task-goal">{task.goal}</p>

      {approval && (
        <div className="approval-banner">
          <div>
            <strong>{approval.kind === 'WORKFLOW' ? '流程等待人工确认' : 'CLI 请求文件写入权限'}</strong>
            <p className="muted">{approval.summary}</p>
          </div>
          <div className="button-row">
            <button className="button" disabled={busy} onClick={() => void action(async () => {await api('/approvals/' + approval.id + '/decide','POST',{approved:false}); await refresh();})}>拒绝</button>
            <button className="button primary" disabled={busy} onClick={() => void action(async () => {await api('/approvals/' + approval.id + '/decide','POST',{approved:true}); await refresh();})}>{approval.kind==='WORKFLOW'?'批准继续':'允许一次'}</button>
          </div>
        </div>
      )}

      {task.status === 'DELIVERING' && <Notice>已加入交付队列，等待 Windows 代理接收并校验落盘…</Notice>}
      {error && <Notice error>{error}</Notice>}

      {/* Focused Sub-Tabs — Zero vertical scroll wall */}
      <div className="subtabs" role="tablist" aria-label="任务视图切换">
        <button type="button" role="tab" aria-selected={sub==='logs'} onClick={() => setSub('logs')}>
          实时日志 <span className="tab-chip">{live.state}</span>
        </button>
        {task.mode !== 'single' && (
          <button type="button" role="tab" aria-selected={sub==='timeline'} onClick={() => setSub('timeline')}>
            接力时间线
          </button>
        )}
        <button type="button" role="tab" aria-selected={sub==='files'} onClick={() => setSub('files')}>
          文件与交付 {!active && fileCount > 0 && <span className="tab-chip">{fileCount}</span>}
        </button>
        <span className="subtabs-id">ID <code>{task.id}</code></span>
      </div>

      <div className="stage-body">
        {sub === 'logs' && (
          <div>
            <div className="terminal-head">
              <span className="terminal-dots"><i/><i/><i/><span>执行终端</span></span>
              <span className="muted">{live.state}</span>
            </div>
            <div className="transcript" aria-live="polite">
              {transcript.length === 0 && <p className="muted">&gt; 暂无运行输出。点击上方按钮启动，或切换「接力时间线 / 文件与交付」查看产物。</p>}
              {transcript.map(item => <p className={item.type === 'message_chunk' ? 'message' : 'log-entry'} key={item.id}>{item.text}</p>)}
            </div>
          </div>
        )}

        {sub === 'timeline' && task.mode !== 'single' && (
          <TimelineContent task={task} onChange={refresh}/>
        )}

        {sub === 'files' && (
          <div className="stack">
            <div className="split">
              <p className="muted">输入文件放 <code>input/</code>，智能体在 <code>work/</code> 干活，成品输出在 <code>output/</code>。</p>
              {!active && (
                <div className="button-row">
                  <button type="button" className="button" onClick={onOpenDevices}><PixelIcon name="devices" size={13}/>从 Windows 取物</button>
                  <label className="button file-button">
                    <PixelIcon name="upload" size={13}/>上传文件
                    <input aria-label="上传文件" type="file" multiple disabled={busy} onChange={e => {
                      const selected = Array.from(e.currentTarget.files ?? []); e.currentTarget.value='';
                      void action(async () => {
                        try {for (const file of selected) await uploadFile(task.id,file,setProgress); await loadFiles();}
                        finally {setProgress(undefined);}
                      });
                    }}/>
                  </label>
                </div>
              )}
            </div>
            {progress !== undefined && <progress value={progress} max={100} aria-label="上传进度"/>}
            {active ? (
              <p className="muted">任务执行中，完成后即可浏览、下载或安全回传到 Windows。</p>
            ) : (
              <div className="file-list">
                {Object.entries(names).map(([area,label]) => (
                  <div key={area}>
                    <h3><PixelIcon name="folder" size={12}/>{label}</h3>
                    {files?.[area as keyof Areas]?.length ? (
                      <ul>{files[area as keyof Areas].map(file => (
                        <li key={file.path}>
                          <a download href={'/api/v1' + base + '/files/download?' + new URLSearchParams({area,path:file.path})}>{file.path}</a>
                          <span className="muted">{(file.size/1024).toFixed(1)} KiB</span>
                        </li>
                      ))}</ul>
                    ) : <p className="muted">空目录</p>}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      {showFollowup && <Dialog label="发送后续指令" onClose={() => setShowFollowup(false)}>
        <form className="form-stack" onSubmit={startFollowup}>
          <label>指令内容<textarea value={prompt} onChange={e => setPrompt(e.target.value)} rows={4} maxLength={5000} required autoFocus/></label>
          <label className="check"><input type="checkbox" checked={resume} onChange={e => setResume(e.target.checked)}/> 恢复上次 CLI 会话上下文</label>
          <div className="button-row">
            <button type="button" className="button" onClick={() => setShowFollowup(false)}>取消</button>
            <button className="button primary" disabled={busy}>发送并继续</button>
          </div>
        </form>
      </Dialog>}

      {deliverOpen && <DeliverModal task={task} onClose={() => setDeliverOpen(false)} onDelivered={refresh}/>}
    </section>
  );
}
