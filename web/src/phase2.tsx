import {useEffect,useState,type FormEvent} from 'react';
import {api,errorText} from './api';
import {Dialog,Notice,PageTitle} from './components';
import {PixelAvatar,PixelIcon,PixelSelect} from './pixel';
import {HarnessPanel} from './settings';
import {providers,statuses,type Device,type Task,type Role,type Workflow} from './types';

/* ================= Connections Hub (CLI + Windows Devices) ================= */

export function ConnectionsPage({sub, onSubChange, tasks, onPull}: {
  sub: 'cli' | 'devices';
  onSubChange: (s: 'cli' | 'devices') => void;
  tasks: Task[];
  onPull: () => Promise<void>;
}) {
  return <>
    <div className="page-title">
      <div className="seg-bar" role="tablist" aria-label="连接类型">
        <button type="button" role="tab" aria-selected={sub==='cli'} onClick={() => onSubChange('cli')}>
          <PixelIcon name="harness" size={13}/>官方 CLI 工匠
        </button>
        <button type="button" role="tab" aria-selected={sub==='devices'} onClick={() => onSubChange('devices')}>
          <PixelIcon name="devices" size={13}/>Windows 电脑
        </button>
      </div>
    </div>
    {sub === 'cli' ? <HarnessPanel/> : <DevicesPanel tasks={tasks} onPull={onPull}/>}
  </>;
}

function useDevices() {
  const [devices,setDevices]=useState<Device[]>([]);
  const [failure,setFailure]=useState('');
  const refresh=async()=>setDevices(await api<Device[]>('/devices'));
  useEffect(()=>{
    const load=()=>void refresh().catch(e=>setFailure(errorText(e)));
    load();
    const timer=window.setInterval(load,3500);
    return ()=>window.clearInterval(timer);
  },[]);
  return {devices,refresh,failure};
}

function DevicesPanel({tasks,onPull}: {tasks:Task[];onPull:()=>Promise<void>}) {
  const {devices,refresh,failure}=useDevices();
  const [pair,setPair]=useState<{token:string;expires_at:number}>();
  const [browse,setBrowse]=useState<Device>();
  const [revoke,setRevoke]=useState<Device>();
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  async function action(run:()=>Promise<void>){
    setError('');setBusy(true);
    try{await run();}catch(e){setError(errorText(e));}finally{setBusy(false);}
  }
  return <div className="stack">
    <PageTitle
      title="Windows 设备"
      subtitle="本地仅做白名单文件同步（零远程命令执行），支持手机隔空取物与写前自动备份。"
      action={<button className="button primary" disabled={busy} onClick={()=>void action(async()=>setPair(await api('/devices/pairing-token','POST')))}><PixelIcon name="key" size={13}/>生成配对码</button>}
    />
    {(error||failure)&&<Notice error>{error||failure}</Notice>}
    {pair&&<section className="panel stack">
      <div className="split"><h2>一次性配对码（5 分钟有效）</h2><button className="text-button" onClick={()=>setPair(undefined)}>关闭</button></div>
      <output className="pair-token">{pair.token}</output>
      <p className="muted">在 Windows 运行 <code>.\deploy\setup-windows.ps1</code> 或 <code>atelier-agent.exe pair</code> 粘贴此配对码即可。</p>
      <div className="button-row left"><button className="button" onClick={()=>void action(()=>navigator.clipboard.writeText(pair.token))}>复制配对码</button></div>
    </section>}
    <div className="two-columns">
      {devices.length===0&&<section className="panel empty">
        <PixelIcon name="devices" size={28}/>
        <h2>还没有连接 Windows 电脑</h2>
        <p>点右上角「生成配对码」，在本地运行 <code>setup-windows.ps1</code> 30 秒完成向导接入。</p>
      </section>}
      {devices.map(d=><section className="panel" key={d.id}>
        <div className="split">
          <div className="harness-head"><PixelIcon name="devices" size={18}/><div><h2>{d.name}</h2><p className="muted">最后在线 {new Date(d.last_seen_at*1000).toLocaleString()}</p></div></div>
          <span className={'status ' + (d.revoked_at ? 'revoked' : d.online ? 'online' : '')}>{d.revoked_at?'已吊销':d.online?'在线':'离线'}</span>
        </div>
        {!d.revoked_at&&<div className="button-row left">
          <button className="button primary" disabled={!d.online} onClick={()=>setBrowse(d)}><PixelIcon name="folder" size={13}/>浏览白名单（隔空取物）</button>
          <button className="text-button" onClick={()=>setRevoke(d)}>吊销设备</button>
        </div>}
      </section>)}
    </div>
    {browse&&<DeviceBrowser device={browse} tasks={tasks.filter(t=>t.status==='DRAFT')} onClose={()=>setBrowse(undefined)} onPull={onPull}/>}
    {revoke&&<Dialog label={'吊销 ' + revoke.name} onClose={()=>setRevoke(undefined)}>
      <p className="muted" style={{marginBottom:'0.9rem'}}>确认后设备将立即断开连接并取消待交付队列；如需重新连接，需在电脑重新配对生成新密钥。</p>
      {error&&<Notice error>{error}</Notice>}
      <div className="button-row"><button className="button" onClick={()=>setRevoke(undefined)}>取消</button><button className="button primary" disabled={busy} onClick={()=>void action(async()=>{
        await api('/devices/'+revoke.id+'/revoke','POST');await refresh();setRevoke(undefined);
      })}>确认吊销</button></div>
    </Dialog>}
  </div>;
}

type BrowseResult={roots:number;entries?:{name:string;dir:boolean;size:number}[]};

function DeviceBrowser({device,tasks,onClose,onPull}:{device:Device;tasks:Task[];onClose:()=>void;onPull:()=>Promise<void>}) {
  const [root,setRoot]=useState(-1);
  const [folder,setFolder]=useState('');
  const [selected,setSelected]=useState('');
  const [result,setResult]=useState<BrowseResult>();
  const [task,setTask]=useState(tasks[0]?.id??'');
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  const [message,setMessage]=useState('');
  const location=root<0?'':String(root)+(folder?'/'+folder:'');
  useEffect(()=>{
    let active=true;
    setResult(undefined);setError('');setSelected('');
    void api<BrowseResult>('/devices/'+device.id+'/browse?'+new URLSearchParams({path:location}))
      .then(data=>{if(active)setResult(data);}).catch(e=>{if(active)setError(errorText(e));});
    return ()=>{active=false;};
  },[device.id,location]);
  async function pull(){
    setBusy(true);setError('');setMessage('');
    try{
      const path=[folder,selected].filter(Boolean).join('/')||'.';
      await api('/tasks/'+task+'/files/pull-from-device','POST',{device_id:device.id,location:{root,path}});
      await onPull();setMessage('文件已校验并保存到任务工作区。');
    }catch(e){setError(errorText(e));}finally{setBusy(false);}
  }
  return <Dialog label={'隔空取物 · ' + device.name} onClose={onClose} wide>
    {root>=0&&<div className="split"><button className="text-button" disabled={busy} onClick={()=>{
      if(folder)setFolder(folder.split('/').slice(0,-1).join('/'));else setRoot(-1);
    }}>← 上一级</button><code className="path-text">{location}</code></div>}
    {error&&<Notice error>{error}</Notice>}{message&&<Notice>{message}</Notice>}
    {!result&&!error&&<p className="muted">正在读取 Windows 白名单目录…</p>}
    <ul className="bridge-list">
      {root<0&&Array.from({length:result?.roots??0},(_,i)=><li key={i}><button className="button" disabled={busy} onClick={()=>{setRoot(i);setFolder('');}}><PixelIcon name="folder" size={13}/>白名单目录 #{i}</button></li>)}
      {result?.entries?.map(e=><li key={e.name}>
        {e.dir?<button className="button" disabled={busy} onClick={()=>setFolder([folder,e.name].filter(Boolean).join('/'))}><PixelIcon name="folder" size={13}/>{e.name}/</button>:
          <label className="check"><input type="radio" name="device-file" checked={selected===e.name} disabled={busy} onChange={()=>setSelected(e.name)}/>{e.name}</label>}
        {!e.dir&&<span className="muted">{(e.size/1024).toFixed(1)} KiB</span>}
      </li>)}
    </ul>
    {root>=0&&<div className="form-stack">
      <label>拉取至草稿任务<PixelSelect disabled={busy} value={task} onChange={e=>setTask(e.target.value)}>
        <option value="">选择草稿任务</option>{tasks.map(t=><option key={t.id} value={t.id}>{t.title}</option>)}
      </PixelSelect></label>
      <div className="button-row">
        <button className="button" onClick={onClose}>关闭</button>
        <button className="button primary" disabled={!task||busy||!result} onClick={()=>void pull()}>{busy?'正在传输…':selected?'拉取所选文件':'拉取当前目录'}</button>
      </div>
    </div>}
  </Dialog>;
}

/* ================= Diff & Windows Delivery Modal ================= */

type Change={path:string;kind:string;before?:string;file?:{sha256:string;size:number}};
type Diff={token:string;source_device:string;project:Change[]|null;inbox:Change[]|null};
const changes:Record<string,string>={added:'新增',modified:'修改',deleted:'软删'};

export function DeliverModal({task, onClose, onDelivered}: {task: Task; onClose: () => void; onDelivered: () => Promise<void>}) {
  const [diff,setDiff]=useState<Diff>();
  const [mode,setMode]=useState('A');
  const [device,setDevice]=useState('');
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  const [devices,setDevices]=useState<Device[]>([]);
  const path='/tasks/'+task.id+'/files';
  const ready=task.status==='COMPLETED'||task.status==='READY_TO_DELIVER';

  useEffect(() => {
    let alive = true;
    void Promise.all([api<Diff>(path+'/diff'),api<Device[]>('/devices')])
      .then(([d,devs]) => {
        if (!alive) return;
        const activeDevs = devs.filter(x=>!x.revoked_at);
        setDiff(d);setDevices(activeDevs);setMode('A');setDevice(activeDevs[0]?.id??'');
      }).catch(e => {if (alive) setError(errorText(e));});
    return () => {alive = false;};
  }, [path]);

  async function deliver(){
    setBusy(true);setError('');
    try{
      await api(path+'/deliver','POST',{device_id:mode==='B'?diff?.source_device:device,mode,token:diff?.token});
      await onDelivered();
      onClose();
    }catch(e){setError(errorText(e));}finally{setBusy(false);}
  }

  const list=mode==='A'?diff?.inbox:diff?.project;
  return <Dialog label="审阅变更并回传 Windows" onClose={onClose} wide>
    {error&&<Notice error>{error}</Notice>}
    {!diff&&!error&&<p className="muted">正在对比任务基线生成变更清单…</p>}
    {diff&&<div className="form-stack">
      <label>交付模式
        <PixelSelect value={mode} onChange={e=>setMode(e.target.value)}>
          <option value="A">独立收件箱（不碰原项目，最安全）</option>
          <option value="B" disabled={!diff.source_device}>项目增量回写（覆盖自动备份、删除进回收箱）</option>
        </PixelSelect>
      </label>
      {list?.length ? (
        <ul className="bridge-list">{list.map(c=><li key={c.path}><span className="path-text">{c.path}</span><span className="status">{changes[c.kind]}</span></li>)}</ul>
      ) : <p className="muted">当前模式下暂无文件变更。</p>}
      {diff.project?.length ? <a className="text-button" download href={'/api/v1'+path+'/diff?format=patch'}>↓ 下载文本补丁 (.patch)</a> : null}
      {ready&&<>
        <label>目标 Windows 设备
          <PixelSelect value={mode==='B'?diff.source_device:device} disabled={mode==='B'} onChange={e=>setDevice(e.target.value)}>
            <option value="">选择设备</option>
            {devices.map(d=><option key={d.id} value={d.id}>{d.name} · {d.online?'在线':'离线（开机自动补拉）'}</option>)}
          </PixelSelect>
        </label>
        <div className="button-row">
          <button type="button" className="button" onClick={onClose}>取消</button>
          <button className="button primary" disabled={busy||!list?.length||(mode==='A'?!device:!devices.some(d=>d.id===diff.source_device))} onClick={()=>void deliver()}>批准并回传</button>
        </div>
      </>}
    </div>}
  </Dialog>;
}

/* ================= Quest Relay Timeline (Embedded in Task Sub-Tab) ================= */

type Run={id:string;step_id:string;role_id:string;harness_id:keyof typeof providers;status:string};

export function TimelineContent({task,onChange}:{task:Task;onChange:()=>Promise<void>}) {
  const [runs,setRuns]=useState<Run[]>([]);
  const [saving,setSaving]=useState(false);
  const [id,setId]=useState('');
  const [name,setName]=useState('');
  const [error,setError]=useState('');
  const [saved,setSaved]=useState(false);
  useEffect(()=>{
    let current=true;
    const load=()=>void api<Run[]>('/tasks/'+task.id+'/runs').then(rows=>{if(current)setRuns(rows.reverse());}).catch(e=>{if(current)setError(errorText(e));});
    load();
    const timer=window.setInterval(load,3000);
    return ()=>{current=false;window.clearInterval(timer);};
  },[task.id]);
  async function save(e:FormEvent<HTMLFormElement>){
    e.preventDefault();setError('');
    try{await api('/tasks/'+task.id+'/save-as-workflow','POST',{id,name});setSaved(true);setSaving(false);await onChange();}
    catch(e){setError(errorText(e));}
  }
  return <div className="stack">
    {error&&<Notice error>{error}</Notice>}
    {saved&&<Notice>已固化为可复用的 YAML 工作流模板。</Notice>}
    {!runs.length && <p className="muted">流程尚未启动，点击上方「开始执行」后将在此实时显示各角色接力进度。</p>}
    {runs.length > 0 && <ol className="timeline">{runs.map(r=><li key={r.id}>
      <div className="timeline-left">
        <PixelAvatar id={r.role_id ? r.harness_id : 'human'} size={28}/>
        <div><strong>{r.step_id}</strong><small>{r.role_id||'人工审批'}{r.role_id&&' · '+(providers[r.harness_id]||r.harness_id)}</small></div>
      </div>
      <span className={'status ' + r.status.toLowerCase()}>{statuses[r.status]||r.status}</span>
    </li>)}</ol>}
    {!saved && task.mode==='dynamic' && ['READY_TO_DELIVER','COMPLETED'].includes(task.status) && (
      <div className="button-row left">
        <button className="button" onClick={() => setSaving(true)}>将此动态路线存为 SOP 模板</button>
      </div>
    )}
    {saving && <Dialog label="保存为工作流模板" onClose={() => setSaving(false)}>
      <form className="form-stack" onSubmit={save}>
        <label>模板 ID<input value={id} placeholder="例如：my-dev-flow" onChange={e=>setId(e.target.value)} pattern="[a-zA-Z0-9][a-zA-Z0-9_\\-]{0,63}" required autoFocus/></label>
        <label>模板名称<input value={name} placeholder="例如：常规代码重构流水线" onChange={e=>setName(e.target.value)} maxLength={128} required/></label>
        <div className="button-row">
          <button type="button" className="button" onClick={() => setSaving(false)}>取消</button>
          <button className="button primary">保存模板</button>
        </div>
      </form>
    </Dialog>}
  </div>;
}

/* ================= Workflows & Roles (Card Grid + Modal Editor) ================= */

const blankRole:Role={id:'',name:'',harness_id:'gemini',model:'',system_prompt:'',permission_policy:'workspace_write',timeout_sec:600};
const permLabels:Record<string,string>={workspace_write:'工作区写入',read_only:'只读审查',strict:'严格审批'};

export function WorkflowPage(){
  const [sub,setSub]=useState<'roles'|'templates'>('templates');
  const [roles,setRoles]=useState<Role[]>([]);
  const [workflows,setWorkflows]=useState<Workflow[]>([]);
  const [editingRole,setEditingRole]=useState<Role|null>(null);
  const [editingYaml,setEditingYaml]=useState<string|null>(null);
  const [error,setError]=useState('');
  const [message,setMessage]=useState('');

  async function load(){
    const [roles,flows]=await Promise.all([api<Record<string,Role>>('/roles'),api<Workflow[]>('/workflows')]);
    setRoles(Object.values(roles));setWorkflows(flows);
  }
  async function act(run:()=>Promise<unknown>){
    setError('');setMessage('');
    try{await run();await load();setMessage('已保存。');}
    catch(e){setError(errorText(e));}
  }
  useEffect(()=>{void load().catch(e=>setError(errorText(e)));},[]);

  return <div className="stack">
    <div className="page-title">
      <div className="seg-bar" role="tablist" aria-label="编排视图">
        <button type="button" role="tab" aria-selected={sub==='templates'} onClick={() => setSub('templates')}>
          <PixelIcon name="workflows" size={13}/>工作流模板 ({workflows.length})
        </button>
        <button type="button" role="tab" aria-selected={sub==='roles'} onClick={() => setSub('roles')}>
          <PixelIcon name="harness" size={13}/>工坊角色 ({roles.length})
        </button>
      </div>
      {sub === 'templates' ? (
        <button className="button primary" onClick={() => setEditingYaml('id: custom-flow\nname: 新建接力流水线\nmax_total_turns: 6\nsteps:\n  - id: plan\n    role: architect\n    prompt_template: "阅读需求并输出计划到 .atelier/plan.md：{{.TaskGoal}}"\n    outputs: [".atelier/plan.md"]\n')}>
          <PixelIcon name="plus" size={13}/>新建模板
        </button>
      ) : (
        <button className="button primary" onClick={() => setEditingRole(blankRole)}>
          <PixelIcon name="plus" size={13}/>新建角色
        </button>
      )}
    </div>

    {error&&<Notice error>{error}</Notice>}
    {message&&<Notice>{message}</Notice>}

    {sub === 'templates' && (
      <div className="two-columns">
        {workflows.length === 0 && <section className="panel empty"><p>暂无模板，点击右上角创建。</p></section>}
        {workflows.map(w => (
          <section className="panel stack" key={w.id}>
            <div className="split">
              <div>
                <p className="eyebrow">{w.id}</p>
                <h2>{w.name}</h2>
              </div>
              <span className="status completed">YAML SOP</span>
            </div>
            <p className="muted">{w.description || '多智能体接力流水线模板'}</p>
            <div className="button-row left">
              <button className="button" onClick={() => setEditingYaml(w.yaml)}>编辑 YAML</button>
              <button className="text-button" onClick={()=>{if(window.confirm('删除模板 '+w.name+'？'))void act(()=>api('/workflows/'+w.id,'DELETE'));}}>删除</button>
            </div>
          </section>
        ))}
      </div>
    )}

    {sub === 'roles' && (
      <div className="two-columns">
        {roles.map(r => (
          <section className="panel stack" key={r.id}>
            <div className="split">
              <div className="harness-head">
                <PixelAvatar id={r.harness_id} size={36}/>
                <div>
                  <h2>{r.name}</h2>
                  <p className="muted">{providers[r.harness_id]}{r.model ? ' · ' + r.model : ''}</p>
                </div>
              </div>
              <span className="status">{permLabels[r.permission_policy] || r.permission_policy}</span>
            </div>
            <p className="muted clamp-2">{r.system_prompt || '使用默认角色指令'}</p>
            <div className="split" style={{marginBottom:0}}>
              <span className="muted">ID <code>{r.id}</code> · 超时 {r.timeout_sec}s</span>
              <div className="button-row">
                <button className="button" onClick={() => setEditingRole(r)}>编辑</button>
                <button className="text-button" onClick={()=>{if(window.confirm('删除角色 '+r.name+'？'))void act(()=>api('/roles/'+r.id,'DELETE'));}}>删除</button>
              </div>
            </div>
          </section>
        ))}
      </div>
    )}

    {editingRole && <Dialog label={editingRole.id ? '编辑角色 · ' + editingRole.name : '新建工坊角色'} onClose={() => setEditingRole(null)} wide>
      <form className="form-stack" onSubmit={e=>{e.preventDefault();const cur=editingRole;setEditingRole(null);void act(()=>api('/roles/'+encodeURIComponent(cur.id),'PUT',cur));}}>
        <div className="two-columns">
          <label>角色 ID<input value={editingRole.id} placeholder="例如：coder" onChange={e=>setEditingRole({...editingRole,id:e.target.value})} maxLength={64} required/></label>
          <label>角色名称<input value={editingRole.name} placeholder="例如：工程师" onChange={e=>setEditingRole({...editingRole,name:e.target.value})} maxLength={128} required/></label>
        </div>
        <div className="two-columns">
          <label>执行 CLI
            <PixelSelect value={editingRole.harness_id} onChange={e=>setEditingRole({...editingRole,harness_id:e.target.value as Role['harness_id']})}>
              {Object.entries(providers).map(([id,name])=><option key={id} value={id}>{name}</option>)}
            </PixelSelect>
          </label>
          <label>权限策略
            <PixelSelect value={editingRole.permission_policy} onChange={e=>setEditingRole({...editingRole,permission_policy:e.target.value})}>
              <option value="workspace_write">工作区写入</option>
              <option value="read_only">只读审查</option>
              <option value="strict">严格审批</option>
            </PixelSelect>
          </label>
        </div>
        <div className="two-columns">
          <label>指定模型（可选）<input value={editingRole.model} placeholder="留空使用 CLI 默认" onChange={e=>setEditingRole({...editingRole,model:e.target.value})} maxLength={128}/></label>
          <label>单步超时（秒）<input type="number" min={10} max={1800} value={editingRole.timeout_sec} onChange={e=>setEditingRole({...editingRole,timeout_sec:Number(e.target.value)})} required/></label>
        </div>
        <label>角色系统指令<textarea value={editingRole.system_prompt} onChange={e=>setEditingRole({...editingRole,system_prompt:e.target.value})} rows={4} maxLength={5000}/></label>
        <div className="button-row">
          <button type="button" className="button" onClick={() => setEditingRole(null)}>取消</button>
          <button className="button primary">保存角色</button>
        </div>
      </form>
    </Dialog>}

    {editingYaml !== null && <Dialog label="编辑工作流模板（YAML）" onClose={() => setEditingYaml(null)} wide>
      <form className="form-stack" onSubmit={e=>{e.preventDefault();const y=editingYaml;setEditingYaml(null);void act(()=>api('/workflows','PUT',{yaml:y}));}}>
        <label>YAML 定义<textarea className="yaml-edit" spellCheck={false} value={editingYaml} rows={15} onChange={e=>setEditingYaml(e.target.value)} maxLength={40000} required/></label>
        <div className="button-row">
          <button type="button" className="button" onClick={() => setEditingYaml(null)}>取消</button>
          <button className="button primary">保存模板</button>
        </div>
      </form>
    </Dialog>}
  </div>;
}
