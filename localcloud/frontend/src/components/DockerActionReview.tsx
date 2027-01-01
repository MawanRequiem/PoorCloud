import {useLang} from '../i18n';
import type {projects} from '../../wailsjs/go/models';

type Props = {
  readonly review: projects.DockerActionReview;
  readonly busy: boolean;
  readonly onCancel: () => void;
  readonly onConfirm: () => void;
};

function localizedAction(kind: string): string {
  switch (kind) {
    case 'build': return 'build';
    case 'pull': return 'penarikan';
    case 'push': return 'pengiriman';
    case 'network': return 'pembuatan jaringan';
    case 'volume': return 'pembuatan volume';
    default: return kind;
  }
}

export function DockerActionReview({review, busy, onCancel, onConfirm}: Props) {
  const {lang} = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const kind = review.kind;
  const term = localizedAction(kind);
  let action = kind;
  if (kind === 'volume') action = 'create volume';
  if (kind === 'network') action = 'create network';
  const title = text(`Review ${review.image ? kind : `new ${kind}`}`, `Tinjau ${term}`);
  return <section className="space-y-3 border-t border-line pt-3 [overflow-wrap:anywhere]" aria-label={text('Docker action review', 'Tinjauan tindakan Docker')}>
    <h3 className="font-semibold">{title}</h3>
    <dl className="grid gap-1 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-x-4">
      <dt className="text-muted">{text('Local daemon', 'Daemon lokal')}</dt><dd className="font-mono">{review.daemon}</dd>
      {review.registry && <><dt className="text-muted">Registry</dt><dd>{review.registry}</dd></>}
      <dt className="text-muted">{review.image ? text('Image reference', 'Referensi image') : text('Name', 'Nama')}</dt><dd>{review.image || review.name}</dd>
      {kind === 'build' && <><dt className="text-muted">{text('Build context', 'Konteks build')}</dt><dd>{review.context}</dd><dt className="text-muted">Dockerfile</dt><dd>{review.dockerfile}</dd><dt className="text-muted">{text('Dockerfile SHA-256', 'SHA-256 Dockerfile')}</dt><dd className="font-mono">{review.dockerfileSHA256}</dd></>}
      {review.previousImage && <><dt className="text-muted">{text('Current tag identity', 'Identitas tag saat ini')}</dt><dd className="font-mono">{review.previousImage}</dd></>}
    </dl>
    {review.previousImage && kind !== 'push' && <p className="text-warn-fg">{text('This can replace an existing local image tag. Other applications may use this tag.', 'Tindakan ini dapat mengganti tag image lokal yang sudah ada. Aplikasi lain mungkin menggunakan tag ini.')}</p>}
    {kind === 'build' && <p className="text-warn-fg">{text('Only build trusted Dockerfiles. Docker sends the selected live context to the local daemon, executes build instructions and may access the network. Use the context-root .dockerignore to exclude secrets and unrelated files; Dockerfile-specific ignore files are not used here.', 'Bangun hanya Dockerfile tepercaya. Docker mengirim konteks aktif yang dipilih ke daemon lokal, menjalankan instruksi build, dan dapat mengakses jaringan. Gunakan .dockerignore di akar konteks untuk mengecualikan rahasia dan file yang tidak terkait; file ignore khusus Dockerfile tidak digunakan di sini.')}</p>}
    {kind === 'pull' && <p className="text-muted">{text(`Docker will download the selected image from ${review.registry} using Docker’s existing credentials to the reviewed local daemon. Remote tags can change after review; Docker resolves the tag when the request runs.`, `Docker akan mengunduh image yang dipilih dari ${review.registry} menggunakan kredensial Docker yang sudah ada ke daemon lokal yang ditinjau. Tag jarak jauh dapat berubah setelah ditinjau; Docker menyelesaikan tag saat permintaan dijalankan.`)}</p>}
    {kind === 'push' && <p className="text-warn-fg">{text(`Docker will upload this image to ${review.registry} using Docker’s existing credential helpers. Credentials are not entered, stored, or changed here. Remote tags can change after review; image contents may become public or replace a remote tag.`, `Docker akan mengunggah image ini ke ${review.registry} menggunakan helper kredensial Docker yang sudah ada. Kredensial tidak dimasukkan, disimpan, atau diubah di sini. Tag jarak jauh dapat berubah setelah ditinjau; isi image mungkin menjadi publik atau mengganti tag jarak jauh.`)}</p>}
    {kind === 'volume' && <p className="text-warn-fg">{text('Creates an empty local-driver persistent volume. Creation is not reversible through this review. Volume removal is unsupported: names are reusable and volumes may contain shared or irreplaceable data.', 'Membuat volume persisten driver lokal yang kosong. Pembuatan tidak dapat dibatalkan melalui tinjauan ini. Penghapusan volume tidak didukung: nama dapat digunakan kembali dan volume mungkin berisi data bersama atau yang tidak dapat diganti.')}</p>}
    {kind === 'network' && <p className="text-muted">{text('Creates a Docker bridge network; no container is attached.', 'Membuat jaringan bridge Docker tanpa kontainer yang terhubung.')}</p>}
    <div className="flex flex-wrap gap-2"><button type="button" className="panel-button" disabled={busy} onClick={onCancel}>{text('Cancel review', 'Batalkan tinjauan')}</button><button type="button" className="rounded-lg bg-accent px-4 py-2 font-semibold text-on-accent disabled:opacity-50" disabled={busy} onClick={onConfirm}>{text(`Confirm ${action}`, `Konfirmasi ${term}`)}</button></div>
  </section>;
}
