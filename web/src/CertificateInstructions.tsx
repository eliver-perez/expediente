import { useRef, useState } from 'react';
import { ModalCloseButton } from './ActionButtons';
import { useModalDialog } from './useModalDialog';

const platforms = ['Windows', 'macOS', 'Ubuntu'] as const;

export function CertificateInstructions() {
  const [open, setOpen] = useState(false);
  const [platform, setPlatform] = useState<typeof platforms[number]>('Windows');
  const dialog = useRef<HTMLDialogElement>(null);
  useModalDialog(dialog, () => setOpen(false), open);
  return <><button type="button" className="secondary" onClick={() => setOpen(true)}>Instalar o retirar la confianza</button>
    <dialog ref={dialog} className="contract-dialog" aria-labelledby="trust-title">
      <header><h2 id="trust-title">Certificado de confianza de AIDEX</h2><ModalCloseButton onClick={() => setOpen(false)} /></header>
      <p>Instalar esta raíz autoriza al equipo a confiar en certificados que ella firme. Obtén autorización del usuario o del administrador antes de continuar.</p>
      <p>Descarga AIDEX-CA.crt. Compara la huella SHA-256 del certificado con la que te comunique el administrador por un canal independiente, por ejemplo en persona desde el servidor.</p>
      <div className="tabs" role="tablist" aria-label="Sistema operativo">{platforms.map(item =>
        <button key={item} role="tab" className={platform === item ? 'active' : ''} aria-selected={platform === item} aria-controls="trust-steps" onClick={() => setPlatform(item)}>{item}</button>)}</div>
      <div role="tabpanel" id="trust-steps" aria-label={platform}>
        {platform === 'Windows' && <ol>
          <li>En PowerShell, desde la carpeta de descarga, calcula la huella sobre los bytes del certificado.
            <pre>{'$cert = [System.Security.Cryptography.X509Certificates.X509Certificate2]::new((Resolve-Path AIDEX-CA.crt).Path)\n[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($cert.RawData))'}</pre></li>
          <li>Abre AIDEX-CA.crt, selecciona «Instalar certificado», elige «Usuario actual» y sitúalo en «Entidades de certificación raíz de confianza». La instalación para todo el equipo requiere un administrador.</li>
          <li>Para retirarlo, abre certmgr.msc para el usuario o certlm.msc para el equipo. Localiza la raíz por su identidad y huella en el mismo almacén y elimínala.</li>
        </ol>}
        {platform === 'macOS' && <ol>
          <li>En Terminal ejecuta <code>openssl x509 -in AIDEX-CA.crt -noout -fingerprint -sha256</code> y compara el resultado.</li>
          <li>En Acceso a Llaveros, importa el archivo en «Inicio de sesión» o, con autorización administrativa, en «Sistema». Abre el certificado y en «Confiar» establece «Confiar siempre» para SSL. Confirma el cambio.</li>
          <li>Para retirar la confianza, identifica la raíz por su huella en ese llavero, elimínala y confirma.</li>
        </ol>}
        {platform === 'Ubuntu' && <ol>
          <li>Comprueba la huella con <code>openssl x509 -in AIDEX-CA.crt -noout -fingerprint -sha256</code>.</li>
          <li>Con autorización administrativa, copia el archivo PEM y actualiza las raíces del sistema.
            <pre>{'sudo install -m 0644 AIDEX-CA.crt /usr/local/share/ca-certificates/AIDEX-CA.crt\nsudo update-ca-certificates'}</pre></li>
          <li>Para retirarlo, verifica la huella del archivo instalado, elimina ese archivo y ejecuta <code>sudo update-ca-certificates --fresh</code>.</li>
        </ol>}
      </div>
      <p>Reinicia el navegador y abre una de las direcciones HTTPS indicadas por AIDEX. Comprueba que la conexión se valida y que el certificado del sitio corresponde al nombre o IP y a esta raíz.</p>
      <p>Si tu navegador utiliza un almacén independiente, abre su administrador de certificados e importa la misma raíz en «Autoridades» para identificar sitios web. Para revocar la confianza, elimínala también de ese almacén.</p>
    </dialog></>;
}
