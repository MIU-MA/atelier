import {useCallback,useEffect,useState} from 'react';
import {createRoot} from 'react-dom/client';
import {api,errorText} from './api';
import {Account,Mark,Notice,PasskeyButton} from './components';
import {PixelIcon,PixelMeter,type IconName} from './pixel';
import {TaskPage} from './tasks';
import {ConnectionsPage,WorkflowPage} from './phase2';
import {SystemPage} from './settings';
import type {Approval,Metrics,Session,Task} from './types';
import './style.css';

type Tab = 'tasks' | 'workflows' | 'connections' | 'system';

const tabs: {id: Tab; label: string; icon: IconName}[] = [
  {id: 'tasks', label: '工作台', icon: 'tasks'},
  {id: 'workflows', label: '编排', icon: 'workflows'},
  {id: 'connections', label: '连接', icon: 'devices'},
  {id: 'system', label: '系统', icon: 'settings'},
];

type ThemePref = 'auto' | 'dark' | 'light';

function systemTheme(): 'dark' | 'light' {
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

function useTheme() {
  const [pref, setPref] = useState<ThemePref>(() => {
    try {
      const saved = localStorage.getItem('atelier-theme');
      if (saved === 'dark' || saved === 'light' || saved === 'auto') return saved;
    } catch {}
    return 'auto';
  });
  const [sys, setSys] = useState<'dark' | 'light'>(systemTheme);

  useEffect(() => {
    const mq = window.matchMedia?.('(prefers-color-scheme: light)');
    if (!mq) return;
    const sync = () => setSys(mq.matches ? 'light' : 'dark');
    mq.addEventListener('change', sync);
    return () => mq.removeEventListener('change', sync);
  }, []);

  const resolved: 'dark' | 'light' = pref === 'auto' ? sys : pref;

  useEffect(() => {
    document.documentElement.dataset.theme = resolved;
    const color = resolved === 'light' ? '#efe3c8' : '#131424';
    document.querySelectorAll('meta[name="theme-color"]').forEach(el => el.setAttribute('content', color));
    try { localStorage.setItem('atelier-theme', pref); } catch {}
  }, [pref, resolved]);

  const cycle = () => setPref(p => (p === 'auto' ? (sys === 'dark' ? 'light' : 'dark') : p === 'light' ? 'dark' : 'auto'));
  return {pref, resolved, cycle};
}

function App() {
  const theme = useTheme();
  const [session,setSession] = useState<Session>();
  const [error,setError] = useState('');
  const refresh = useCallback(async () => {
    setSession(await api<Session>('/auth/session'));setError('');
  },[]);
  useEffect(() => {
    const load=() => {void refresh().catch(e => setError(errorText(e)));};
    load();
    window.addEventListener('atelier-session-expired',load);
    return () => window.removeEventListener('atelier-session-expired',load);
  },[refresh]);
  if (!session) return <main className="login-shell"><section className="panel login-card">
    <div className="brand"><Mark/><span>ATELIER</span></div>{error ? <><Notice error>{error}</Notice><button className="button" onClick={() => void refresh().catch(e => setError(errorText(e)))}>重试</button></> : <p>正在连接像素工坊…</p>}
  </section></main>;
  return session.authenticated ? <Dashboard session={session} onSession={refresh} theme={theme}/> : <Account session={session} refresh={refresh}/>;
}

function Dashboard({session,onSession,theme}: {session: Session; onSession: () => Promise<void>; theme: {pref: ThemePref; resolved: 'dark' | 'light'; cycle: () => void}}) {
  const [tab,setTab] = useState<Tab>('tasks');
  const [connSub,setConnSub] = useState<'cli' | 'devices'>('cli');
  const [tasks,setTasks] = useState<Task[]>([]);
  const [approvals,setApprovals] = useState<Approval[]>([]);
  const [metrics,setMetrics] = useState<Metrics>();
  const [selected,setSelected] = useState(new URLSearchParams(location.search).get('task') || '');
  const [error,setError] = useState('');

  const refresh=useCallback(async () => {
    const [tasks,approvals,metrics] = await Promise.all([api<Task[]>('/tasks'),api<Approval[]>('/approvals'),api<Metrics>('/system/metrics')]);
    setTasks(tasks);setApprovals(approvals);setMetrics(metrics);setError('');
  },[]);
  useEffect(() => {
    const update=()=>{void refresh().catch(e => setError(errorText(e)));};
    update();const timer=window.setInterval(update,3500);
    return ()=>window.clearInterval(timer);
  },[refresh]);

  function select(id:string) {
    setSelected(id);setTab('tasks');
    history.replaceState(null,'','/?'+new URLSearchParams({task:id}));
  }
  function openConnections(sub: 'cli' | 'devices') {
    setConnSub(sub);
    setTab('connections');
  }

  const current = tasks.find(task => task.id === selected) ?? tasks[0];
  useEffect(() => {
    if (!selected || tasks.some(task => task.id === selected)) return;
    let stillHere=true;
    void api<Task>('/tasks/'+encodeURIComponent(selected)).then(task => {
      if(stillHere)setTasks(previous=>previous.some(item=>item.id===task.id)?previous:[task,...previous]);
    }).catch(() => {});
    return ()=>{stillHere=false;};
  },[selected,tasks]);

  const availMiB = metrics ? Math.floor(metrics.available_bytes / 1048576) : 0;

  return <>
    <header className="topbar">
      <div className="top-inner">
        <button className="brand" onClick={() => setTab('tasks')}><Mark/><span>ATELIER</span></button>
        <nav aria-label="主导航">
          {tabs.map(item => (
            <button key={item.id} aria-current={tab===item.id?'page':undefined} onClick={() => setTab(item.id)}>
              <PixelIcon name={item.icon} size={13}/>
              <span>{item.label}</span>
              {item.id === 'tasks' && approvals.length > 0 && <span className="nav-badge">{approvals.length}</span>}
            </button>
          ))}
        </nav>
        <div className="top-actions">
          <button type="button" className="theme-toggle" onClick={theme.cycle} aria-label="切换主题模式（跟随系统/暗夜/羊皮纸）">
            <PixelIcon name={theme.resolved === 'dark' ? 'moon' : 'sun'} size={13}/>
            <span>{theme.pref === 'auto' ? '随系统' : theme.pref === 'dark' ? '暗夜' : '羊皮纸'}</span>
          </button>
          <button className="text-button" onClick={async () => {try{await api('/auth/logout','POST');await onSession();}catch(e){setError(errorText(e));}}}>退出</button>
        </div>
      </div>
    </header>
    <main className="workspace">
      <div className="hud-bar">
        <span className={'availability '+(metrics?.low_memory?'warning':'')}>{metrics?.low_memory ? '内存偏低' : 'ONLINE'}</span>
        {metrics && <>
          <span className="hud-group">
            <span>槽位</span>
            <PixelMeter value={metrics.active} max={metrics.limit} segments={metrics.limit} warn={metrics.active >= metrics.limit}/>
            <strong>{metrics.active}/{metrics.limit}</strong>
          </span>
          {metrics.waiting > 0 && <span className="hud-group"><span>排队</span><strong>{metrics.waiting}</strong></span>}
          <span className="hud-group">
            <span>RAM</span>
            <PixelMeter value={availMiB} max={2048} segments={8} warn={metrics.low_memory}/>
            <strong>{availMiB} MiB</strong>
          </span>
        </>}
        <span className="hud-shortcuts">
          <button type="button" className="hud-link" onClick={() => openConnections('cli')}>CLI 登录</button>
          <button type="button" className="hud-link" onClick={() => openConnections('devices')}>Windows 设备</button>
        </span>
      </div>
      {error && <Notice error>{error}</Notice>}
      {!session.has_passkey && <section className="panel setup">
        <div><h2>建议绑定 Passkey</h2><p className="muted">绑定手机面容或指纹后，下次免输密码与动态口令一键进入。</p></div>
        <PasskeyButton onChange={onSession}/>
      </section>}
      {approvals.length > 0 && (tab !== 'tasks' || !approvals.some(item => item.task_id === current?.id)) &&
        <Notice><button className="text-button" onClick={() => select(approvals[0].task_id)}>有 {approvals.length} 项待人工审批操作，点击前往处理 →</button></Notice>}
      {tab === 'tasks' && <TaskPage tasks={tasks} current={current} select={select} approvals={approvals} refresh={refresh} onOpenDevices={() => openConnections('devices')}/>}
      {tab === 'workflows' && <WorkflowPage/>}
      {tab === 'connections' && <ConnectionsPage sub={connSub} onSubChange={setConnSub} tasks={tasks} onPull={refresh}/>}
      {tab === 'system' && <SystemPage metrics={metrics} refresh={refresh} onAccount={onSession}/>}
    </main>
  </>;
}
createRoot(document.getElementById('root')!).render(<App/>);
if ('serviceWorker' in navigator) void navigator.serviceWorker.register('/sw.js').catch(() => {});
