import {Children, isValidElement, useEffect, useRef, useState, type ChangeEvent, type ReactElement, type ReactNode} from 'react';
import type {Provider} from './types';

export function PixelCrest({size = 32}: {size?: number}) {
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-svg">
      <rect x="2" y="1" width="12" height="14" fill="#1b1c30"/>
      <rect x="3" y="2" width="10" height="12" fill="#2d3154"/>
      <rect x="6" y="2" width="4" height="2" fill="#f5bd41"/>
      <rect x="5" y="4" width="6" height="2" fill="#ffe28a"/>
      <rect x="4" y="6" width="8" height="4" fill="#fb923c"/>
      <rect x="6" y="6" width="4" height="3" fill="#fff3c4"/>
      <rect x="7" y="7" width="2" height="2" fill="#ffffff"/>
      <rect x="3" y="10" width="10" height="2" fill="#f5bd41"/>
      <rect x="4" y="12" width="8" height="2" fill="#9a6318"/>
      <rect x="1" y="4" width="1" height="8" fill="#52588c"/>
      <rect x="14" y="4" width="1" height="8" fill="#52588c"/>
    </svg>
  );
}

export function PixelAvatar({id, size = 32}: {id: Provider | 'human' | string; size?: number}) {
  switch (id) {
    case 'codex':
      return (
        <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-avatar">
          <rect width="16" height="16" fill="#17243b"/>
          <rect x="4" y="2" width="8" height="2" fill="#38bdf8"/>
          <rect x="3" y="4" width="10" height="6" fill="#1e3a5f"/>
          <rect x="4" y="5" width="8" height="3" fill="#0f172a"/>
          <rect x="5" y="6" width="2" height="1" fill="#7dd3fc"/>
          <rect x="9" y="6" width="2" height="1" fill="#7dd3fc"/>
          <rect x="6" y="8" width="4" height="1" fill="#38bdf8"/>
          <rect x="3" y="10" width="10" height="5" fill="#2563eb"/>
          <rect x="5" y="11" width="6" height="4" fill="#1d4ed8"/>
          <rect x="7" y="11" width="2" height="2" fill="#f5bd41"/>
          <rect x="2" y="11" width="1" height="3" fill="#60a5fa"/>
          <rect x="13" y="11" width="1" height="3" fill="#60a5fa"/>
        </svg>
      );
    case 'gemini':
      return (
        <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-avatar">
          <rect width="16" height="16" fill="#1f1b3a"/>
          <rect x="7" y="1" width="2" height="2" fill="#f5bd41"/>
          <rect x="5" y="3" width="6" height="2" fill="#6366f1"/>
          <rect x="3" y="5" width="10" height="2" fill="#4f46e5"/>
          <rect x="4" y="7" width="8" height="4" fill="#fde6c4"/>
          <rect x="5" y="8" width="2" height="2" fill="#312e81"/>
          <rect x="9" y="8" width="2" height="2" fill="#312e81"/>
          <rect x="5" y="8" width="1" height="1" fill="#a5b4fc"/>
          <rect x="9" y="8" width="1" height="1" fill="#a5b4fc"/>
          <rect x="3" y="11" width="10" height="4" fill="#4338ca"/>
          <rect x="6" y="11" width="4" height="4" fill="#818cf8"/>
          <rect x="7" y="12" width="2" height="2" fill="#ffe28a"/>
        </svg>
      );
    case 'dsh':
      return (
        <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-avatar">
          <rect width="16" height="16" fill="#11272e"/>
          <rect x="4" y="2" width="8" height="3" fill="#0ea5e9"/>
          <rect x="3" y="4" width="10" height="2" fill="#0284c7"/>
          <rect x="4" y="6" width="8" height="4" fill="#f8d8b0"/>
          <rect x="5" y="7" width="2" height="2" fill="#0f172a"/>
          <rect x="9" y="7" width="2" height="2" fill="#0f172a"/>
          <rect x="8" y="6" width="4" height="4" fill="none" stroke="#38bdf8" strokeWidth="1"/>
          <rect x="3" y="10" width="10" height="5" fill="#0f766e"/>
          <rect x="6" y="10" width="4" height="5" fill="#14b8a6"/>
          <rect x="7" y="11" width="2" height="2" fill="#fef08a"/>
        </svg>
      );
    case 'opencode':
      return (
        <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-avatar">
          <rect width="16" height="16" fill="#14291e"/>
          <rect x="3" y="2" width="10" height="8" fill="#334155"/>
          <rect x="4" y="3" width="8" height="6" fill="#064e3b"/>
          <rect x="5" y="5" width="2" height="2" fill="#4ade80"/>
          <rect x="9" y="5" width="2" height="2" fill="#4ade80"/>
          <rect x="6" y="7" width="4" height="1" fill="#86efac"/>
          <rect x="4" y="10" width="8" height="5" fill="#15803d"/>
          <rect x="6" y="11" width="4" height="3" fill="#22c55e"/>
          <rect x="2" y="11" width="2" height="3" fill="#475569"/>
          <rect x="12" y="11" width="2" height="3" fill="#475569"/>
        </svg>
      );
    default:
      return (
        <svg width={size} height={size} viewBox="0 0 16 16" shapeRendering="crispEdges" aria-hidden="true" className="px-avatar">
          <rect width="16" height="16" fill="#2a1e17"/>
          <rect x="3" y="3" width="2" height="4" fill="#f5bd41"/>
          <rect x="7" y="2" width="2" height="5" fill="#ffe28a"/>
          <rect x="11" y="3" width="2" height="4" fill="#f5bd41"/>
          <rect x="3" y="6" width="10" height="2" fill="#d97706"/>
          <rect x="4" y="8" width="8" height="4" fill="#fde6c4"/>
          <rect x="5" y="9" width="2" height="1" fill="#1c1917"/>
          <rect x="9" y="9" width="2" height="1" fill="#1c1917"/>
          <rect x="3" y="12" width="10" height="3" fill="#b45309"/>
          <rect x="7" y="12" width="2" height="3" fill="#ffe28a"/>
        </svg>
      );
  }
}

export type IconName =
  | 'tasks'
  | 'devices'
  | 'workflows'
  | 'harness'
  | 'settings'
  | 'audit'
  | 'sun'
  | 'moon'
  | 'chevron'
  | 'upload'
  | 'folder'
  | 'file'
  | 'bolt'
  | 'shield'
  | 'key'
  | 'plus';

export function PixelIcon({name, size = 14}: {name: IconName; size?: number}) {
  const props = {width: size, height: size, viewBox: '0 0 12 12', shapeRendering: 'crispEdges' as const, 'aria-hidden': true, className: 'px-icon'};
  switch (name) {
    case 'tasks':
      return <svg {...props}><rect x="2" y="1" width="8" height="10" fill="none" stroke="currentColor" strokeWidth="1.5"/><rect x="4" y="3" width="4" height="1.5" fill="currentColor"/><rect x="4" y="6" width="4" height="1.5" fill="currentColor"/><rect x="4" y="8.5" width="3" height="1.5" fill="currentColor"/></svg>;
    case 'devices':
      return <svg {...props}><rect x="1" y="2" width="10" height="6" fill="none" stroke="currentColor" strokeWidth="1.5"/><rect x="4" y="9" width="4" height="1.5" fill="currentColor"/><rect x="2" y="10.5" width="8" height="1" fill="currentColor"/></svg>;
    case 'workflows':
      return <svg {...props}><rect x="1" y="2" width="3" height="3" fill="currentColor"/><rect x="8" y="2" width="3" height="3" fill="currentColor"/><rect x="4" y="3" width="4" height="1.5" fill="currentColor"/><rect x="8" y="7" width="3" height="3" fill="currentColor"/><rect x="9" y="5" width="1.5" height="2" fill="currentColor"/><rect x="1" y="7" width="3" height="3" fill="currentColor"/><rect x="4" y="8" width="4" height="1.5" fill="currentColor"/></svg>;
    case 'harness':
      return <svg {...props}><rect x="1" y="4" width="4" height="4" fill="none" stroke="currentColor" strokeWidth="1.5"/><rect x="5" y="5.2" width="6" height="1.6" fill="currentColor"/><rect x="8" y="6.8" width="1.5" height="2" fill="currentColor"/><rect x="10" y="6.8" width="1.5" height="1.5" fill="currentColor"/></svg>;
    case 'settings':
      return <svg {...props}><rect x="4.5" y="1" width="3" height="2" fill="currentColor"/><rect x="4.5" y="9" width="3" height="2" fill="currentColor"/><rect x="1" y="4.5" width="2" height="3" fill="currentColor"/><rect x="9" y="4.5" width="2" height="3" fill="currentColor"/><rect x="3" y="3" width="6" height="6" fill="none" stroke="currentColor" strokeWidth="1.6"/></svg>;
    case 'audit':
      return <svg {...props}><rect x="2" y="1" width="8" height="10" fill="none" stroke="currentColor" strokeWidth="1.5"/><rect x="2" y="3" width="2" height="1.5" fill="currentColor"/><rect x="2" y="6" width="2" height="1.5" fill="currentColor"/><rect x="5" y="3" width="4" height="1.5" fill="currentColor"/><rect x="5" y="6" width="3" height="1.5" fill="currentColor"/></svg>;
    case 'sun':
      return <svg {...props}><rect x="4" y="4" width="4" height="4" fill="currentColor"/><rect x="5.2" y="1" width="1.6" height="2" fill="currentColor"/><rect x="5.2" y="9" width="1.6" height="2" fill="currentColor"/><rect x="1" y="5.2" width="2" height="1.6" fill="currentColor"/><rect x="9" y="5.2" width="2" height="1.6" fill="currentColor"/><rect x="2" y="2" width="1.5" height="1.5" fill="currentColor"/><rect x="8.5" y="2" width="1.5" height="1.5" fill="currentColor"/><rect x="2" y="8.5" width="1.5" height="1.5" fill="currentColor"/><rect x="8.5" y="8.5" width="1.5" height="1.5" fill="currentColor"/></svg>;
    case 'moon':
      return <svg {...props}><rect x="4" y="2" width="4" height="2" fill="currentColor"/><rect x="2" y="4" width="3" height="4" fill="currentColor"/><rect x="4" y="8" width="5" height="2" fill="currentColor"/><rect x="7" y="7" width="3" height="2" fill="currentColor"/></svg>;
    case 'chevron':
      return <svg {...props}><rect x="2" y="4" width="8" height="1.5" fill="currentColor"/><rect x="3.5" y="5.5" width="5" height="1.5" fill="currentColor"/><rect x="5" y="7" width="2" height="1.5" fill="currentColor"/></svg>;
    case 'upload':
      return <svg {...props}><rect x="5" y="2" width="2" height="6" fill="currentColor"/><rect x="3" y="4" width="2" height="1.5" fill="currentColor"/><rect x="7" y="4" width="2" height="1.5" fill="currentColor"/><rect x="2" y="9" width="8" height="1.5" fill="currentColor"/></svg>;
    case 'folder':
      return <svg {...props}><rect x="1" y="2" width="4" height="2" fill="currentColor"/><rect x="1" y="4" width="10" height="6" fill="none" stroke="currentColor" strokeWidth="1.5"/></svg>;
    case 'file':
      return <svg {...props}><rect x="2" y="1" width="6" height="10" fill="none" stroke="currentColor" strokeWidth="1.5"/><rect x="7" y="1" width="3" height="3" fill="currentColor"/></svg>;
    case 'bolt':
      return <svg {...props}><rect x="6" y="1" width="3" height="2" fill="currentColor"/><rect x="4" y="3" width="4" height="2" fill="currentColor"/><rect x="3" y="5" width="6" height="2" fill="currentColor"/><rect x="5" y="7" width="3" height="2" fill="currentColor"/><rect x="4" y="9" width="2" height="2" fill="currentColor"/></svg>;
    case 'shield':
      return <svg {...props}><rect x="2" y="1" width="8" height="2" fill="currentColor"/><rect x="2" y="3" width="2" height="4" fill="currentColor"/><rect x="8" y="3" width="2" height="4" fill="currentColor"/><rect x="3" y="7" width="6" height="2" fill="currentColor"/><rect x="5" y="9" width="2" height="2" fill="currentColor"/></svg>;
    case 'key':
      return <svg {...props}><rect x="1" y="4" width="4" height="4" fill="currentColor"/><rect x="5" y="5" width="6" height="2" fill="currentColor"/><rect x="9" y="7" width="2" height="2" fill="currentColor"/></svg>;
    case 'plus':
      return <svg {...props}><rect x="5" y="2" width="2" height="8" fill="currentColor"/><rect x="2" y="5" width="8" height="2" fill="currentColor"/></svg>;
  }
}

type OptionItem = {value: string; label: string; disabled?: boolean};

function collectOptions(nodes: ReactNode, out: OptionItem[] = []): OptionItem[] {
  Children.forEach(nodes, node => {
    if (!isValidElement(node)) return;
    const el = node as ReactElement<{value?: string | number; disabled?: boolean; children?: ReactNode}>;
    if (el.type === 'option') {
      const text = Children.toArray(el.props.children).map(c => (typeof c === 'string' || typeof c === 'number' ? String(c) : '')).join('');
      const value = el.props.value !== undefined ? String(el.props.value) : text;
      out.push({value, label: text, disabled: Boolean(el.props.disabled)});
    } else if (el.props?.children) {
      collectOptions(el.props.children, out);
    }
  });
  return out;
}

export function PixelSelect({
  children,
  className = '',
  name,
  value,
  defaultValue,
  disabled,
  required,
  onChange,
}: {
  children: ReactNode;
  className?: string;
  name?: string;
  value?: string | number;
  defaultValue?: string | number;
  disabled?: boolean;
  required?: boolean;
  onChange?: (e: ChangeEvent<HTMLSelectElement>) => void;
}) {
  const options = collectOptions(children);
  const controlled = value !== undefined;
  const [internal, setInternal] = useState(() => (defaultValue !== undefined ? String(defaultValue) : (options[0]?.value ?? '')));
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const current = controlled ? String(value) : internal;
  const activeOption = options.find(o => o.value === current) ?? options[0];

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDocClick);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  function pick(next: string) {
    if (!controlled) setInternal(next);
    setOpen(false);
    if (onChange) {
      onChange({target: {value: next}, currentTarget: {value: next}} as unknown as ChangeEvent<HTMLSelectElement>);
    }
  }

  return (
    <div ref={wrapRef} className={'px-select' + (open ? ' open' : '') + (className ? ' ' + className : '')}>
      {name && <input type="hidden" name={name} value={current}/>}
      {required && <input className="px-sr-req" tabIndex={-1} aria-hidden="true" required value={current} onChange={() => {}}/>}
      <button
        type="button"
        className="px-select-btn"
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen(o => !o)}
      >
        <span className="px-select-label">{activeOption?.label ?? '请选择'}</span>
        <span className="px-select-arrow" aria-hidden="true"><PixelIcon name="chevron" size={12}/></span>
      </button>
      {open && (
        <ul role="listbox" className="px-select-menu">
          {options.map(opt => (
            <li key={opt.value + ':' + opt.label} role="option" aria-selected={opt.value === current}>
              <button
                type="button"
                disabled={opt.disabled}
                className={opt.value === current ? 'px-opt active' : 'px-opt'}
                onClick={() => pick(opt.value)}
              >
                {opt.label}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function PixelMeter({value, max, segments = 8, warn = false}: {value: number; max: number; segments?: number; warn?: boolean}) {
  const ratio = max > 0 ? Math.max(0, Math.min(1, value / max)) : 0;
  const filled = Math.round(ratio * segments);
  return (
    <span className={'px-meter' + (warn ? ' warn' : '')} aria-hidden="true">
      {Array.from({length: segments}, (_, i) => (
        <span key={i} className={i < filled ? 'px-seg on' : 'px-seg'}/>
      ))}
    </span>
  );
}
