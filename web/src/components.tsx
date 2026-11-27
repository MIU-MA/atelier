import {useEffect, useState, type FormEvent, type ReactNode} from 'react';
import {startAuthentication, startRegistration} from '@simplewebauthn/browser';
import {api, errorText} from './api';
import {PixelAvatar, PixelCrest, PixelIcon, type IconName} from './pixel';
import type {Session} from './types';

function webAuthnMessage(error: unknown) {
  if (error instanceof Error && ['NotAllowedError','NotSupportedError','SecurityError'].includes(error.name)) {
    return '设备未完成 Passkey 验证。请检查设备锁屏设置和 HTTPS 连接，再试一次。';
  }
  return errorText(error);
}

export function Mark() {return <PixelCrest size={28}/>;}
export function PageTitle({title, subtitle, icon, action}: {title: string; subtitle?: string; icon?: IconName; action?: ReactNode}) {
  return (
    <div className="page-title">
      <div>
        <h1>{icon && <PixelIcon name={icon} size={17}/>}{title}</h1>
        {subtitle && <p className="muted" style={{marginTop:'0.2rem'}}>{subtitle}</p>}
      </div>
      {action}
    </div>
  );
}
export function Notice({children, error = false}: {children: ReactNode; error?: boolean}) {
  return <div role={error ? 'alert' : 'status'} className={error ? 'notice error' : 'notice'}>{children}</div>;
}
export function Account({session, refresh}: {session: Session; refresh: () => Promise<void>}) {
  const [fallback, setFallback] = useState(!session.has_passkey);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function login(action: () => Promise<void>) {
    setBusy(true); setError('');
    try {await action(); await refresh();} catch (e) {setError(webAuthnMessage(e));} finally {setBusy(false);}
  }
  function password(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    void login(() => api('/auth/login','POST',{password:form.get('password'),totp:form.get('totp')}));
  }
  return <main className="login-shell">
    <section className="login-card panel">
      <div className="brand"><Mark/><span>ATELIER</span></div>
      <div className="party-row">
        <PixelAvatar id="codex" size={28}/>
        <PixelAvatar id="gemini" size={28}/>
        <PixelAvatar id="dsh" size={28}/>
        <PixelAvatar id="opencode" size={28}/>
        <span>像素私人工坊</span>
      </div>
      <h1>{session.initialized ? '进入工坊控制台' : '初始化工坊'}</h1>
      {!session.initialized ? <Notice>请在 VPS 上运行 <code>atelier-hub init</code>，然后刷新此页。</Notice> : <>
        {session.has_passkey && <button className="button primary full" disabled={busy} onClick={() => void login(async () => {
          const optionsJSON = await api<Parameters<typeof startAuthentication>[0]['optionsJSON']>('/auth/passkey/begin','POST');
          const result = await startAuthentication({optionsJSON});
          await api('/auth/passkey/finish','POST',result);
        })}><PixelIcon name="shield" size={14}/>使用 Passkey 登录</button>}
        {session.has_passkey && <button className="text-button" type="button" onClick={() => setFallback(!fallback)}>{fallback ? '收起密码登录' : '使用密码与动态口令'}</button>}
        {fallback && <form className="form-stack" onSubmit={password}>
          <label>密码<input name="password" type="password" autoComplete="current-password" maxLength={256} required/></label>
          <label>动态口令（6 位）<input name="totp" inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} required/></label>
          <button className={session.has_passkey ? 'button full' : 'button primary full'} disabled={busy}>进入工坊</button>
        </form>}
      </>}
      {error && <Notice error>{error}</Notice>}
    </section>
  </main>;
}
export function PasskeyButton({onChange}: {onChange: () => Promise<void>}) {
  const [busy,setBusy] = useState(false);
  const [message,setMessage] = useState('');
  const [error,setError] = useState(false);
  return <div className="form-stack">
    <button className="button" disabled={busy} onClick={async () => {
      setBusy(true);setMessage('');setError(false);
      try {
        const optionsJSON = await api<Parameters<typeof startRegistration>[0]['optionsJSON']>('/auth/passkey/register/begin','POST');
        const response = await startRegistration({optionsJSON});
        await api('/auth/passkey/register/finish','POST',response);
        await onChange();setMessage('Passkey 已注册。');
      } catch (e) {setMessage(webAuthnMessage(e));setError(true);} finally {setBusy(false);}
    }}><PixelIcon name="shield" size={14}/>注册 Passkey</button>
    {message && <Notice error={error}>{message}</Notice>}
  </div>;
}
export function Dialog({children,onClose,label,wide=false}: {children: ReactNode; onClose: () => void; label: string; wide?: boolean}) {
  const [node,setNode] = useState<HTMLDialogElement | null>(null);
  useEffect(() => {if (node && !node.open) node.showModal();return () => {if(node?.open) node.close();};},[node]);
  return <dialog ref={setNode} aria-label={label} onCancel={onClose} className={'dialog panel' + (wide ? ' wide' : '')}>
    <div className="dialog-head">
      <h2>{label}</h2>
      <button type="button" className="text-button" onClick={onClose} aria-label="关闭">✕</button>
    </div>
    {children}
  </dialog>;
}
