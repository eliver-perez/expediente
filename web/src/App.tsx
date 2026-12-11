import { Settings } from './Settings';
import { isSettingsPath } from './SettingsNavigation';
import { SystemErrors } from './SystemErrors';
import { lazy, Suspense, useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, APIError, message, setCSRF, type SessionResponse, type User, type LicenseSummary } from './api';
import { Notice } from './components';
import { Libraries } from './Libraries';
import { Search } from './Search';
import { Brand } from './Brand';
import { Account } from './Account';
import { License, licenseStateLabel } from './License';
import { Users } from './Users';
import { Backups } from './Backups';
import { Eula } from './Eula';
import { About } from './About';
import { Access, Events } from './Activity';

const Dashboard = lazy(() => import('./Dashboard').then(module => ({ default: module.Dashboard })));

export function App() {
  const [user, setUser] = useState<User | null>(null);
  const [license, setLicense] = useState<LicenseSummary | null>(null);
  const [eulaAccepted, setEulaAccepted] = useState(false);
  const [initializing, setInitializing] = useState(true);
  const [path, setPath] = useState(window.location.pathname);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [mobileMenu, setMobileMenu] = useState(false);
  const navigate = useCallback((destination: string) => { window.history.pushState({}, '', destination); setPath(destination); }, []);
  const endSession = useCallback((text: string) => { setCSRF(''); setUser(null); setNotice(text); setError(''); navigate('/login'); }, [navigate]);
  const refreshSession = useCallback(async () => {
    const session = await api<SessionResponse>('/auth/session');
    setCSRF(session.csrf_token); setUser(session.user); setLicense(session.license ?? null); setEulaAccepted(session.eula_accepted);
  }, []);
  useEffect(() => {
    function sessionEnded(event: Event) {
      const failure = (event as CustomEvent<APIError>).detail;
      endSession(failure.code === 'SESSION_REQUIRED' ? '' : failure.message);
    }
    const pop = () => setPath(window.location.pathname);
    window.addEventListener('session-ended', sessionEnded); window.addEventListener('popstate', pop);
    refreshSession().catch(error => { if (!(error instanceof APIError && error.status === 401)) setError(message(error)); }).finally(() => setInitializing(false));
    return () => { window.removeEventListener('session-ended', sessionEnded); window.removeEventListener('popstate', pop); };
  }, [endSession, refreshSession]);
  useEffect(() => {
    if (!user) return;
    const check = () => { void refreshSession().catch(error => { if (!(error instanceof APIError && error.status === 401)) setError(message(error)); }); };
    const interval = window.setInterval(check, 30_000);
    let lastActivity = -Infinity;
    const activity = (event: Event) => {
      const now = performance.now();
      if (!event.isTrusted || (event instanceof KeyboardEvent && event.repeat) || now - lastActivity < 10_000) return;
      lastActivity = now;
      void api('/auth/activity', { method: 'POST' }).catch(() => { /* API handles session invalidation. */ });
    };
    window.addEventListener('focus', check); window.addEventListener('license-access-changed', check); window.addEventListener('pointerdown', activity); window.addEventListener('keydown', activity);
    return () => { window.clearInterval(interval); window.removeEventListener('focus', check); window.removeEventListener('license-access-changed', check); window.removeEventListener('pointerdown', activity); window.removeEventListener('keydown', activity); };
  }, [user?.id, refreshSession]);
  async function login(event: FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError('');
    const form = event.currentTarget; const data = new FormData(form);
    try {
      const session = await api<SessionResponse>('/auth/login', { method: 'POST', body: { username: data.get('username'), password: data.get('password') } });
      form.reset(); setCSRF(session.csrf_token); setUser(session.user); setNotice(''); navigate('/account'); await refreshSession();
    } catch (error) { setError(message(error)); } finally { setBusy(false); }
  }
  async function logout() {
    setBusy(true); setError('');
    try { await api('/auth/logout', { method: 'POST' }); endSession('Has cerrado tu sesión.'); }
    catch (error) { setError(message(error)); } finally { setBusy(false); }
  }
  if (initializing) return <main className="loading" role="status">Preparando tu espacio de trabajo…</main>;
  if (!user) return <main className="login-layout">
    <section className="login-intro"><Brand dark variant="horizontal" className="login-brand" /><div><p className="eyebrow">ESPACIO DE TRABAJO LOCAL</p><h1>Tu biblioteca digital,<br />ordenada y al alcance.</h1><p>Accede con tu cuenta personal para continuar.</p></div><p className="intro-footer">Organiza, consulta y da seguimiento a tus expedientes.</p></section>
    <section className="login-form"><div className="login-box"><p className="eyebrow">BIENVENIDO</p><h2>Iniciar sesión</h2><p className="muted">Introduce los datos de tu cuenta.</p><Notice text={notice} kind={notice.includes('otro equipo') ? 'error' : 'success'} /><Notice text={error} />
      <form onSubmit={login} className="form-grid"><label>Usuario<input name="username" autoComplete="username" autoFocus required maxLength={80} /></label><label>Contraseña<input name="password" type="password" autoComplete="current-password" required maxLength={128} /></label><button disabled={busy}>{busy ? 'Ingresando…' : 'Entrar'}</button></form>
      <p className="login-help">Si olvidaste tu contraseña, contacta al administrador de la instalación.</p>
    </div></section>
  </main>;
  const can = (permission: string) => user.permissions.includes(permission);
  const locked = !license?.read_allowed;
  const canRestore = !!license?.write_allowed && can('restore.manage');
  const essential = ['/account', '/admin/users', '/admin/access', '/admin/license', '/admin/backups'];
  const links = [{ path: '/admin/dashboard', label: 'Dashboard', available: can('system.configure') }, { path: '/libraries', label: 'Bibliotecas', available: true }, { path: '/search', label: 'Buscar documentos', available: true }, { path: '/account', label: 'Mi cuenta', available: true },
    { path: '/admin/users', label: 'Usuarios', available: can('users.manage') },
    { path: '/admin/access', label: 'Accesos', available: can('sessions.read_all') && can('authentication_attempts.read') },
    { path: '/admin/events', label: 'Eventos', available: can('audit.read_global') },
    { path: '/admin/errors', label: 'Registro de errores', available: can('system.configure') },
    { path: '/admin/settings', label: 'Ajustes', available: can('system.configure') },
    { path: '/admin/backups', label: canRestore ? 'Respaldos y restauración' : 'Respaldos', available: can('backup.manage') || canRestore },
    { path: '/admin/license', label: 'Licencia', available: can('license.manage') }];
  let content = <Account user={user} onPasswordChanged={() => endSession('Contraseña actualizada. Inicia sesión con tu nueva contraseña.')} />;
  // Activation must remain reachable while acceptance is pending. Every other
  // protected route stays behind the contract, including direct navigation.
  if (!eulaAccepted && path === '/admin/license' && can('license.manage')) content = <License onChange={refreshSession} />;
  else if (!eulaAccepted) content = <Eula onAccepted={refreshSession} onRejected={logout} canAccept={can('license.manage')} />;
  else if (path === '/admin/about') content = <About />;
  else if (path === '/admin/eula') content = <Eula onAccepted={refreshSession} onRejected={logout} canAccept={can('license.manage')} />;
  else if (locked && !essential.includes(path)) content = <section className="card"><h1>Funciones documentales suspendidas</h1><p>{license?.state === 'expired' ? 'Terminó el periodo de tolerancia. Renueva la suscripción para volver a consultar y gestionar documentos.' : 'Activa una licencia válida para acceder a las bibliotecas y expedientes.'}</p>{can('license.manage') ? <button onClick={() => navigate('/admin/license')}>Administrar licencia</button> : <p>Contacta al administrador de esta instalación.</p>}</section>;
  else if (path === '/libraries') content = <Libraries user={user} />;
  else if (path === '/search') content = <Search />;
  else if (path === '/admin/users' && can('users.manage')) content = <Users currentUser={user} refreshSession={refreshSession} />;
  else if (path === '/admin/access' && can('sessions.read_all') && can('authentication_attempts.read')) content = <Access />;
  else if (path === '/admin/events' && can('audit.read_global')) content = <Events />;
  else if (path === '/admin/dashboard' && can('system.configure')) content = <Suspense fallback={<p role="status">Preparando Dashboard…</p>}><Dashboard /></Suspense>;
  else if (path === '/admin/errors' && can('system.configure')) content = <SystemErrors />;
  else if (path === '/admin/backups' && (can('backup.manage') || canRestore)) content = <Backups canBackup={can('backup.manage')} canRestore={canRestore} />;
  else if (isSettingsPath(path) && can('system.configure')) content = <Settings path={path} navigate={navigate} />;
  else if (path === '/admin/license' && can('license.manage')) content = <License onChange={refreshSession} />;
  else if (path.startsWith('/admin/')) content = <Notice text="No tienes permiso para consultar esta página." />;
  return <div className="app-layout"><aside className="sidebar"><Brand dark variant="vertical" className="sidebar-brand" />{eulaAccepted ? <><button className="secondary mobile-nav-toggle" type="button" aria-expanded={mobileMenu} aria-controls="main-nav" onClick={() => setMobileMenu(!mobileMenu)}>Menú</button><p className="nav-label">ESPACIO DE TRABAJO</p><nav id="main-nav" className={mobileMenu ? 'is-open' : ''} aria-label="Principal">{links.filter(link => !locked || essential.includes(link.path)).filter(link => link.available).map(link => <a key={link.path} href={link.path} aria-current={(path === link.path || link.path === '/admin/settings' && isSettingsPath(path)) ? 'page' : undefined} onClick={event => { event.preventDefault(); setError(''); setMobileMenu(false); navigate(link.path); }}>{link.label}</a>)}<a href="/admin/about" aria-current={path === '/admin/about' ? 'page' : undefined} onClick={event => { event.preventDefault(); setMobileMenu(false); navigate('/admin/about'); }}>Acerca de AIDEX</a></nav></> : can('license.manage') && <nav aria-label="Administración de activación"><a href="/admin/license" onClick={event => { event.preventDefault(); navigate('/admin/license'); }}>Administrar licencia</a><a href="/admin/eula" onClick={event => { event.preventDefault(); navigate('/admin/eula'); }}>Leer contrato</a></nav>}</aside>
    <div className="workspace"><header className="topbar"><Brand className="topbar-brand" /><div><span className="user-name">{user.display_name}</span><button className="secondary" disabled={busy} onClick={() => void logout()}>Cerrar sesión</button></div></header><main className="main-content"><Notice text={error} />{license && (license.state !== "active" && license.state !== "development" || license.clock_warning) && <div className="license-banner" role="status">Licencia: {licenseStateLabel(license.state, license.read_allowed)}. {license.clock_warning ? "Revisa la fecha del equipo. " : ""}{!license.read_allowed ? "Las funciones documentales están suspendidas. " : !license.write_allowed ? "Las modificaciones documentales están suspendidas. " : ""}{can("license.manage") && <a href="/admin/license" onClick={event => { event.preventDefault(); navigate("/admin/license"); }}>Administrar licencia</a>}</div>}{content}</main><footer className="workspace-footer">AIDEX · Tu biblioteca digital, ordenada y al alcance.</footer></div>
  </div>;
}
