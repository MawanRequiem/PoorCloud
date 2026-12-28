import type { projects } from '../../wailsjs/go/models';

type Props = {
  review: projects.DockerActionReview;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
};

export function DockerActionReview({review, busy, onCancel, onConfirm}: Props) {
  return <div className="space-y-3 border-t border-line pt-3 [overflow-wrap:anywhere]" aria-label="Docker action review">
    <h3 className="font-semibold">Review {review.image ? review.kind : `new ${review.kind}`}</h3>
    <dl className="grid gap-1 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-x-4">
      <dt className="text-muted">Local daemon</dt><dd className="font-mono">{review.daemon}</dd>
      {review.registry&&<><dt className="text-muted">Registry</dt><dd>{review.registry}</dd></>}
      <dt className="text-muted">{review.image?'Image reference':'Name'}</dt><dd>{review.image||review.name}</dd>
      {review.kind==='build'&&<><dt className="text-muted">Build context</dt><dd>{review.context}</dd><dt className="text-muted">Dockerfile</dt><dd>{review.dockerfile}</dd><dt className="text-muted">Dockerfile SHA-256</dt><dd className="font-mono">{review.dockerfileSHA256}</dd></>}
      {review.previousImage&&<><dt className="text-muted">Current tag identity</dt><dd className="font-mono">{review.previousImage}</dd></>}
    </dl>
    {review.previousImage&&review.kind!=='push'&&<p className="text-warn-fg">This can replace an existing local image tag. Other applications may use this tag.</p>}
    {review.kind==='build'&&<p className="text-warn-fg">Only build trusted Dockerfiles. Docker sends the selected live context to the local daemon, executes build instructions and may access the network. Use the context-root .dockerignore to exclude secrets and unrelated files; Dockerfile-specific ignore files are not used here.</p>}
    {review.kind==='pull'&&<p className="text-muted">Docker will download the selected image from {review.registry} using Docker’s existing credentials to the reviewed local daemon. Remote tags can change after review; Docker resolves the tag when the request runs.</p>}
    {review.kind==='push'&&<p className="text-warn-fg">Docker will upload this image to {review.registry} using Docker’s existing credential helpers. Credentials are not entered, stored, or changed here. Remote tags can change after review; image contents may become public or replace a remote tag.</p>}
    {review.kind==='volume'&&<p className="text-warn-fg">Creates an empty local-driver persistent volume. Creation is not reversible through this review. Volume removal is unsupported: names are reusable and volumes may contain shared or irreplaceable data.</p>}
    {review.kind==='network'&&<p className="text-muted">Creates a Docker bridge network; no container is attached.</p>}
    <div className="flex flex-wrap gap-2"><button className="panel-button" disabled={busy} onClick={onCancel}>Cancel review</button><button className="rounded-lg bg-accent px-4 py-2 font-semibold text-on-accent disabled:opacity-50" disabled={busy} onClick={onConfirm}>Confirm {review.image?review.kind:`create ${review.kind}`}</button></div>
  </div>;
}
