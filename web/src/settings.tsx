import {useEffect,useState,type FormEvent} from 'react';
import {api,errorText} from './api';
import {Notice,PageTitle,PasskeyButton} from './components';
import {PixelAvatar,PixelIcon,PixelSelect} from './pixel';
import {providers,type Audit,type Challenge,type Channel,type Metrics,type Probe,type Provider} from './types';

const authNames: Record<string,string> = {unknown:'未探活',authenticated:'已登录',unauthenticated:'未登录',expired:'已过期',key_configured:'已配 Key'};

export function HarnessPanel() {
  const [probes,setProbes] = useState<Probe[]>([]);
  const [error,setError] = useState('');
  useEffect(() => {void api<Probe[]>('/harnesses').then(setProbes).catch(e => setError(errorText(e)));},[]);
  return <div className="stack">
    <PageTitle title="官方 CLI 工匠" subtitle="全部走官方原生登录与隔离配置，不代理、不改写任何订阅凭据。"/>
    {error && <Notice error>{error}</Notice>}
    <div className="two-columns">{probes.map(probe => <HarnessCard key={probe.id} initial={probe}/>)}</div>
  </div>;
}

function HarnessCard({initial}: {initial: Probe}) {
  const [probe,setProbe] = useState(initial);
  const [challenge,setChallenge] = useState<Challenge>();
  const [busy,setBusy] = useState(false);
  const [message,setMessage] = useState('');
  const [error,setError] = useState(false);
  const base = '/harnesses/' + initial.id;
  const pending = challenge && ['starting','waiting','checking'].includes(challenge.status);
  const loginID = challenge?.auth_session_id;
  const loopback=challenge?.mode==='loopback_callback';
  const oauth=initial.id==='codex'||initial.id==='gemini';
  useEffect(() => {
    if (!pending || !loginID) return;
    const timer = window.setInterval(() => {
      void api<Challenge>(base + '/auth/' + loginID).then(setChallenge).catch(e => {setMessage(errorText(e));setError(true);setChallenge(undefined);});
    }, 1800);
    return () => window.clearInterval(timer);
  },[base,pending,loginID]);
  async function action(fn: () => Promise<void>) {
    setBusy(true);setError(false);setMessage('');
    try {await fn();} catch (e) {setError(true);setMessage(errorText(e));} finally {setBusy(false);}
  }
  async function storeKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form=e.currentTarget, data=new FormData(form);
    await action(async () => {await api(base+'/secret','PUT',{key:data.get('key')});form.reset();setMessage('API Key 已加密保存。');});
  }
  const saveProbe = async () => setProbe(await api<Probe>(base+'/probe','POST'));
  return <section className="panel stack">
    <div className="split" style={{marginBottom:0}}>
      <div className="harness-head">
        <PixelAvatar id={initial.id} size={38}/>
        <div>
          <h2>{providers[initial.id as Provider]}</h2>
          <p className="muted">{probe.version ? 'v' + probe.version : '未检测到二进制'}</p>
        </div>
      </div>
      <span className={'status ' + (probe.installed ? probe.auth_state : '')}>{probe.installed ? authNames[probe.auth_state] : '未安装'}</span>
    </div>
    {probe.detail && <p className="muted">{probe.detail}</p>}
    <div className="button-row left">
      {oauth && <button className="button primary" disabled={busy || !probe.installed || Boolean(pending)} onClick={() => void action(async () => {setChallenge(await api<Challenge>(base+'/auth/start','POST'));})}>官方登录</button>}
      <button className="button" disabled={busy || !probe.installed} onClick={() => void action(saveProbe)}>探活</button>
      {oauth && <button className="text-button" disabled={busy || !probe.installed || Boolean(pending)} onClick={() => void action(async () => {setChallenge(await api<Challenge>(base+'/auth/start?mode=loopback_callback','POST'));})}>回调模式</button>}
    </div>
    {challenge && <div className="challenge">
      <p>{challenge.instructions}</p>
      {challenge.url && <a className="button" href={challenge.url} target="_blank" rel="noreferrer">打开官方授权页</a>}
      {challenge.user_code && <output className="device-code">{challenge.user_code}</output>}
      {challenge.needs_input && <form className="form-stack" onSubmit={e => {
        e.preventDefault();const form=e.currentTarget, data=new FormData(form);
        void action(async () => {await api(base+'/auth/submit','POST',{session:loginID,code:data.get('code')});form.reset();});
      }}>
        <label>{loopback?'完整本地回调 URL':'一次性授权码'}<input name="code" type="password" autoComplete="off" maxLength={loopback?8192:512} required/></label>
        <button className="button primary" disabled={busy}>{loopback?'回放授权回调':'提交授权码'}</button>
      </form>}
      {pending && <button className="text-button" disabled={busy} onClick={() => void action(async () => {await api(base+'/auth/'+loginID,'DELETE');setChallenge(undefined);})}>取消登录</button>}
    </div>}
    <details className="px-fold" open={!oauth}>
      <summary>{initial.id==='opencode'?'OpenRouter API Key 设置':'API Key 保险箱（可选）'}</summary>
      <form className="form-stack" onSubmit={storeKey} style={{marginTop:'0.65rem'}}>
        <label>{initial.id==='opencode'?'OpenRouter API Key':'API Key'}<input name="key" type="password" autoComplete="off" maxLength={512} required/></label>
        <div className="button-row left">
          <button className="button" disabled={busy}>保存密钥</button>
          <button type="button" className="text-button" disabled={busy} onClick={() => void action(async () => {await api(base+'/secret','PUT',{key:''});setMessage('API Key 已移除。');})}>移除</button>
        </div>
      </form>
    </details>
    {message && <Notice error={error}>{message}</Notice>}
  </section>;
}

/* ================= Unified System Page (Slots & Notify + Security & Audit) ================= */

const channelNames: Record<string,string> = {feishu:'飞书机器人',wecom:'企业微信机器人',bark:'Bark / 通用 Webhook'};
const eventLabels: Record<string,string> = {approval_required:'待人工审批',task_completed:'任务完成',task_failed:'任务失败',harness_auth_expired:'CLI 登录异常'};

export function SystemPage({metrics, refresh, onAccount}: {metrics?: Metrics; refresh: () => Promise<void>; onAccount: () => Promise<void>}) {
  const [sub,setSub] = useState<'general' | 'security'>('general');
  const [channels,setChannels] = useState<Channel[]>([]);
  const [entries,setEntries] = useState<Audit[]>([]);
  const [error,setError] = useState('');
  const [pending,setPending] = useState(false);

  useEffect(() => {void api<Channel[]>('/notifications').then(setChannels).catch(e => setError(errorText(e)));},[]);
  const loadAudit = () => {void api<Audit[]>('/audit').then(setEntries).catch(e => setError(errorText(e)));};
  useEffect(() => {if (sub === 'security') loadAudit();},[sub]);

  async function slots(limit: number) {
    setPending(true);setError('');
    try {await api('/system/slots','PUT',{limit});await refresh();}
    catch(e){setError(errorText(e));} finally{setPending(false);}
  }

  return <div className="stack">
    <div className="page-title">
      <div className="seg-bar" role="tablist" aria-label="系统设置视图">
        <button type="button" role="tab" aria-selected={sub==='general'} onClick={() => setSub('general')}>
          <PixelIcon name="settings" size={13}/>槽位与通知
        </button>
        <button type="button" role="tab" aria-selected={sub==='security'} onClick={() => setSub('security')}>
          <PixelIcon name="shield" size={13}/>安全与审计
        </button>
      </div>
      {sub === 'security' && <button className="button" onClick={loadAudit}>刷新审计</button>}
    </div>
    {error && <Notice error>{error}</Notice>}

    {sub === 'general' && <>
      <section className="panel slot-bar">
        <div>
          <h2>1C2G 并发槽位上限</h2>
          <p className="muted">控制 VPS 上同时运行的 CLI 子进程数，默认 1 个最稳防 OOM。</p>
        </div>
        <div style={{minWidth:'14rem'}}>
          <PixelSelect value={metrics?.limit ?? 1} disabled={pending || !metrics} onChange={e => void slots(Number(e.target.value))}>
            <option value={1}>1 个槽位（默认，推荐）</option>
            <option value={2}>2 个槽位（轻量并发）</option>
          </PixelSelect>
        </div>
      </section>

      <h2 className="section-title">手机推送渠道（可多选并存）</h2>
      <div className="channels">{channels.map(channel => <ChannelCard key={channel.id} channel={channel} onSaved={setChannels}/>)}</div>
    </>}

    {sub === 'security' && <>
      <section className="panel slot-bar">
        <div>
          <h2>Passkey 无密码登录</h2>
          <p className="muted">为当前手机或电脑添加硬件生物识别密钥，替代密码与动态口令。</p>
        </div>
        <PasskeyButton onChange={onAccount}/>
      </section>
      <section className="panel">
        <h2 style={{marginBottom:'0.75rem'}}>不可篡改审计日志</h2>
        <div className="audit-list">
          {entries.map(e => <div key={e.id}><div><strong>{e.event}</strong><span>{e.actor} · {new Date(e.created_at*1000).toLocaleString()}</span></div><code>{e.target}</code></div>)}
          {entries.length===0 && <p className="muted">暂无审计记录。</p>}
        </div>
      </section>
    </>}
  </div>;
}

function ChannelCard({channel,onSaved}: {channel: Channel; onSaved: (channels: Channel[]) => void}) {
  const [busy,setBusy] = useState(false);
  const [message,setMessage] = useState('');
  const [failed,setFailed] = useState(false);
  async function action(fn: () => Promise<void>) {
    setBusy(true);setFailed(false);setMessage('');
    try {await fn();} catch (e) {setFailed(true);setMessage(errorText(e));} finally {setBusy(false);}
  }
  function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form=e.currentTarget, data=new FormData(form);
    const url=String(data.get('url') || '');
    const config=url ? {url,sign:String(data.get('sign') || ''),group:String(data.get('group') || ''),sound:String(data.get('sound') || ''),generic:data.has('generic')} : undefined;
    void action(async () => {
      await api('/notifications','PUT',{id:channel.id,enabled:data.has('enabled'),events:[...data.getAll('events'),'approval_required'],config});
      onSaved(await api<Channel[]>('/notifications'));
      form.querySelectorAll<HTMLInputElement>('input[type="password"], input[type="text"]').forEach(input => {input.value='';});
      setMessage('配置已保存。');
    });
  }
  return <section className="panel stack">
    <div className="split" style={{marginBottom:0}}>
      <h3>{channelNames[channel.id]}</h3>
      <span className={'status ' + (channel.enabled ? 'completed' : '')}>{channel.enabled ? '已启用' : channel.configured ? '已配置' : '未配置'}</span>
    </div>
    <form className="form-stack" onSubmit={save}>
      <label className="check"><input name="enabled" type="checkbox" defaultChecked={channel.enabled}/> 启用此渠道</label>
      <label>Webhook URL<input name="url" type="password" autoComplete="off" maxLength={2048} placeholder={channel.configured ? '留空保留原地址' : 'https://…'}/></label>
      {channel.id === 'feishu' && <label>签名密钥（可选）<input name="sign" type="password" autoComplete="off" maxLength={256}/></label>}
      {channel.id === 'bark' && <details className="px-fold">
        <summary>高级选项（分组 / 铃声 / 通用 Webhook）</summary>
        <div className="form-stack" style={{marginTop:'0.6rem'}}>
          <label>推送分组<input name="group" type="text" maxLength={80}/></label>
          <label>铃声<input name="sound" type="text" maxLength={80}/></label>
          <label className="check"><input name="generic" type="checkbox"/> 通用 JSON Webhook（兼容钉钉/Server酱）</label>
        </div>
      </details>}
      <details className="px-fold">
        <summary>接收事件筛选</summary>
        <div className="form-stack" style={{marginTop:'0.55rem'}}>
          <label className="check"><input type="checkbox" checked disabled/> 待人工审批（必选）</label>
          {Object.entries(eventLabels).filter(([key]) => key !== 'approval_required').map(([key,label]) => <label className="check" key={key}>
            <input type="checkbox" name="events" value={key} defaultChecked={channel.events.includes(key)}/> {label}
          </label>)}
        </div>
      </details>
      <div className="button-row left">
        <button className="button primary" disabled={busy}>保存</button>
        <button className="button" type="button" disabled={busy || !channel.configured} onClick={() => void action(async () => {
          await api('/notifications/'+channel.id+'/test','POST');setMessage('测试通知已发送。');
        })}>测试</button>
      </div>
      {message && <Notice error={failed}>{message}</Notice>}
    </form>
  </section>;
}
