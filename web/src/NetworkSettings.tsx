import { useToastState } from './feedback';
import { useEffect, useState } from 'react';
import { api, formatDate, message } from './api';
import { Notice } from './components';
import { Accordion } from './Accordion';

import { CertificateInstructions } from './CertificateInstructions';

interface Diagnostic {
  custom_port?: number;
  certificate: { state: string; expires?: string; authority?: string; ca_expires?: string; fingerprint?: string; renewal: string; urls?: string[] };

  mode: string; listen_address: string; port: number; revision: string; editable: boolean;
  listening: boolean; local_url: string; platform: string; interfaces_error: boolean;
  interfaces: { name: string; address: string; url: string; suggested: boolean }[];
  firewall: { state: string; message: string; checks: string[]; instructions: string };
}
const modes: Record<string, string> = { local: 'Acceso local (HTTP)', lan: 'Red local (LAN · HTTP)', managed: 'Red local segura (HTTPS)', custom: 'HTTPS personalizado' };

export function NetworkSettings() {
  const [status, setStatus] = useState<Diagnostic | null>(null);
  const [mode, setMode] = useState('local');
  const [port, setPort] = useState(18090);
  const [error, setError] = useState('');
  const [notice, setNotice] = useToastState();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    api<Diagnostic>('/system/network', { signal: controller.signal }).then(value => { setStatus(value); setMode(value.mode); setPort(value.port); })
      .catch(cause => { if (!controller.signal.aborted) setError(message(cause)); });
    return () => controller.abort();
  }, []);
  async function prepare() {
    setBusy(true); setError('');
    try { setStatus(await api<Diagnostic>('/system/network/authority', { method: 'POST' })); }
    catch (cause) { setError(message(cause)); } finally { setBusy(false); }
  }
  async function run(save: boolean) {
    if (!status) return;
    setBusy(true); setError(''); setNotice('');
    try {
      const value = await api<Diagnostic>('/system/network', save ? { method: 'PUT', body: { mode, port, revision: status.revision } } : {});
      setStatus(value); setMode(value.mode); setPort(value.port);
      if (save && (value.local_url !== status.local_url || value.mode === 'custom' && status.mode !== 'custom')) {
        const next = new URL(value.local_url);
        const localBrowser = ['127.0.0.1', 'localhost'].includes(window.location.hostname);
        if (value.mode === 'managed' && !localBrowser && !value.certificate.urls?.some(url => new URL(url).hostname === window.location.hostname)) {
          setNotice('Abre una de las direcciones HTTPS del certificado para continuar.'); return;
        }
        if (value.mode === 'managed' || value.mode === 'lan') {
          if (!localBrowser) {
            const currentHost = window.location.hostname;
            if (value.mode === 'managed' || value.interfaces.some(item => item.address === currentHost)) next.hostname = currentHost;
            else if (value.interfaces.length) next.hostname = (value.interfaces.find(item => item.suggested) || value.interfaces[0]).address;
            else { setNotice(`Desde el equipo de AIDEX abre ${value.local_url}.`); return; }
          }
        } else if (value.mode === 'local' && !localBrowser) {
          setNotice(`Desde el equipo de AIDEX abre ${value.local_url}.`); return;
        }
        next.pathname = window.location.pathname;
        window.location.assign(next.href);
        return;
      }
      if (save) setNotice(value.mode === 'local' ? 'Acceso local guardado. Continúa desde el equipo donde está instalado AIDEX.' : 'Acceso en red guardado. Prueba una de las direcciones indicadas desde otro equipo de tu red.');
    } catch (cause) { setError(message(cause)); } finally { setBusy(false); }
  }
  return <><header className="page-heading"><p className="eyebrow">CONFIGURACIÓN DE AIDEX</p><h2>Acceso y red</h2><p>Elige desde qué equipos se puede acceder a esta instalación.</p></header>
    <Notice text={error} /><Notice text={notice} kind="success" />
    {!status ? <p role="status">Consultando el servicio y el firewall…</p> : <>
      <section className="card"><h2>Acceso a AIDEX</h2>
        {status.editable ? <form className="form-grid" onSubmit={event => { event.preventDefault(); void run(true); }}>
          <label>Modo de acceso<select value={mode} disabled={busy} onChange={event => {
            const selected = event.target.value; setMode(selected); setPort(selected === 'custom' && status.custom_port ? status.custom_port : status.port);
          }}>{Object.entries(modes).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
          <p className="muted">Para una mayor seguridad en las comunicaciones, recomendamos utilizar HTTPS mediante un certificado TLS de confianza.</p>
          {mode === 'custom' && <p>El administrador del equipo prepara el certificado y la clave o el proxy autorizado en el perfil local <code>custom_https</code>. {status.custom_port ? 'El perfil está disponible.' : 'Prepara el perfil y reinicia el servicio para habilitar esta opción.'}</p>}
          {mode === 'managed' && <p>Antes de guardar, instala la autoridad de esta instalación en los equipos autorizados, incluido el servidor si abres AIDEX desde él.</p>}
          {mode === 'managed' && !status.certificate.fingerprint && <button type="button" disabled={busy} onClick={() => void prepare()}>Preparar autoridad certificadora</button>}

          <label>Puerto TCP<input type="number" inputMode="numeric" min={1} max={65535} step={1} value={port} disabled={busy || mode === 'custom'} onChange={event => setPort(Number(event.target.value))} required /></label>
          <p>Dirección local actual: <strong>{status.local_url}</strong>. Si cambias el puerto, el navegador abrirá la dirección nueva al terminar.</p>
          {mode === 'lan' && <p>Utiliza esta opción en una red de confianza: el acceso HTTP no cifra la conexión. Cada usuario necesita iniciar sesión. AIDEX no configura el router ni publica la instalación en Internet.</p>}
          {mode === 'local' && status.mode === 'lan' && <p>Al guardar, los demás equipos dejarán de tener acceso. Podrás continuar desde el equipo donde está instalado AIDEX.</p>}
          <button disabled={busy || mode === 'managed' && !status.certificate.fingerprint || mode === 'custom' && !status.custom_port || mode === status.mode && port === status.port}>{busy ? 'Comprobando…' : 'Guardar servidor y conexión'}</button><small>El cambio se aplica al guardar y permanece después de reiniciar. Los trabajos documentales continúan. En Windows, los cambios de puerto LAN requieren «Configurar servidor AIDEX» para actualizar el firewall con permisos de administrador.</small>
        </form> : <p>Esta instalación utiliza HTTPS o una configuración de red personalizada. Se conserva su configuración; los cambios deben realizarlos su administrador.</p>}
      </section>
      {(mode === 'managed' || status.certificate.fingerprint || status.certificate.state !== 'inactive') && <section className="card">
        <h2>Certificados HTTPS</h2>
        <dl className="network-facts">
          <dt>Certificado del servidor</dt><dd>{{ valid: 'Vigente', expired: 'Fuera de vigencia', inactive: 'HTTPS directo inactivo', proxy: 'Gestionado por el proxy' }[status.certificate.state]}</dd>
          {['valid', 'expired'].includes(status.certificate.state) && <><dt>Vencimiento del servidor</dt><dd>{formatDate(status.certificate.expires || null)}</dd></>}
          <dt>Renovación</dt><dd>{{ automatic: 'Automática, 30 días antes del vencimiento', recovery: 'Requiere revisión desde el servidor', replace_ca: 'Sustituye la autoridad antes de su vencimiento', customer: 'A cargo del administrador del certificado', inactive: 'Inactiva' }[status.certificate.renewal]}</dd>
          {status.certificate.fingerprint && <><dt>Autoridad de AIDEX</dt><dd>{status.certificate.authority}</dd><dt>Vencimiento de la autoridad</dt><dd>{formatDate(status.certificate.ca_expires || null)}</dd><dt>Huella SHA-256 de la autoridad</dt><dd className="path-text">{status.certificate.fingerprint}</dd></>}
        </dl>
        {status.certificate.urls?.map(url => <p key={url}><a href={url}>{url}</a></p>)}
        <div className="actions">{status.certificate.fingerprint && <a className="button secondary" download="AIDEX-CA.crt" href="/api/v1/system/network/AIDEX-CA.crt">Descargar AIDEX-CA.crt</a>}<CertificateInstructions /></div>
      </section>}
      <section className="card"><div className="section-heading"><h2>Diagnóstico de conexión</h2><button className="secondary" disabled={busy} onClick={() => void run(false)}>Ejecutar diagnóstico</button></div>
        <dl className="network-facts"><dt>Estado del servicio</dt><dd>{status.listening ? 'Correcto · puerto en escucha' : 'No se pudo confirmar la escucha'}</dd><dt>Modo actual</dt><dd>{modes[status.mode]}</dd><dt>Dirección de escucha</dt><dd>{status.listen_address}</dd><dt>Puerto</dt><dd>{status.port}</dd><dt>{status.editable ? 'Acceso desde el equipo de AIDEX' : 'URL configurada'}</dt><dd className="path-text">{status.local_url}</dd></dl>
        {status.mode === 'lan' && <><h3>Acceso desde la red</h3>{status.interfaces.filter(item => item.suggested).map(item => <p key={item.name+item.address}><a href={item.url}>{item.url}</a> <span className="muted">· {item.name}</span></p>)}
          {!status.interfaces.some(item => item.suggested) && <p>No se detectaron direcciones IPv4 recomendadas. Revisa las conexiones de red del equipo.</p>}</>}
        {status.interfaces_error && <p>No se pudieron consultar las interfaces de red.</p>}
        <Accordion title="Interfaces IPv4 disponibles">{status.interfaces.map(item => <p key={item.name+item.address}>{item.name} · {item.address}{!item.suggested && ' · Posible adaptador virtual o VPN'}</p>)}{!status.interfaces.length && <p>No hay interfaces IPv4 conectadas para acceso en red.</p>}</Accordion>
        <h3>Firewall</h3><p role="status">{status.firewall.message}</p>{status.firewall.checks.length > 0 && <ul>{status.firewall.checks.map(check => <li key={check}>{check}</li>)}</ul>}<p>{status.firewall.instructions}</p>
        {status.mode === 'lan' && <p>El acceso desde la red está habilitado, pero el firewall del sistema puede impedir conexiones al puerto {status.port}. Este diagnóstico local no sustituye una prueba desde otro equipo.</p>}
      </section>
    </>}
  </>;
}
