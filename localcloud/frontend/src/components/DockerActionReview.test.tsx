import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { DockerActionReview } from "./DockerActionReview";
import { LangProvider } from "../i18n";
import { projects } from "../../wailsjs/go/models";

const cases = [
  {
    kind: "build", confirm: "Konfirmasi build", image: "app:release", registry: undefined,
    context: "/srv/project", dockerfile: "/srv/project/Dockerfile", previousImage: undefined,
    details: ["/srv/project", "/srv/project/Dockerfile", "Dockerfile", ".dockerignore", "konteks", "rahasia"],
  },
  {
    kind: "pull", confirm: "Konfirmasi penarikan", image: "registry.example/team/api:latest", registry: "registry.example",
    context: undefined, dockerfile: undefined, previousImage: "sha256:old-pull-image",
    details: ["registry.example", "registry.example/team/api:latest", "kredensial", "tag", "berubah"],
  },
  {
    kind: "push", confirm: "Konfirmasi pengiriman", image: "registry.example/team/api:latest", registry: "registry.example",
    context: undefined, dockerfile: undefined, previousImage: "sha256:push-image-id",
    details: ["registry.example", "registry.example/team/api:latest", "kredensial", "publik", "tag"],
  },
  {
    kind: "volume", confirm: "Konfirmasi pembuatan volume", image: undefined, registry: undefined,
    context: undefined, dockerfile: undefined, previousImage: undefined,
    details: ["volume persisten", "data", "tidak dapat dibatalkan"],
  },
  {
    kind: "network", confirm: "Konfirmasi pembuatan jaringan", image: undefined, registry: undefined,
    context: undefined, dockerfile: undefined, previousImage: undefined,
    details: ["bridge", "tanpa kontainer yang terhubung"],
  },
] as const;

const makeReview = (entry: (typeof cases)[number]) => projects.DockerActionReview.createFrom({
  id: `review-${entry.kind}`,
  kind: entry.kind,
  image: entry.image,
  registry: entry.registry,
  context: entry.context,
  dockerfile: entry.dockerfile,
  dockerfileSHA256: entry.kind === "build" ? "sha256:dockerfile-hash" : undefined,
  daemon: "desktop-linux-test-daemon",
  previousImage: entry.previousImage,
  name: entry.kind === "volume" ? "customer-data-vol" : entry.kind === "network" ? "isolated-net" : undefined,
});

beforeEach(() => localStorage.setItem("lc-lang", "id"));
afterEach(() => localStorage.removeItem("lc-lang"));

const renderReview = (entry: (typeof cases)[number], busy = false) => {
  const onCancel = vi.fn();
  const onConfirm = vi.fn();
  render(<LangProvider><DockerActionReview review={makeReview(entry)} busy={busy} onCancel={onCancel} onConfirm={onConfirm} /></LangProvider>);
  return { review: screen.getByRole("region", { name: "Tinjauan tindakan Docker" }), onCancel, onConfirm };
};

it.each(cases)("shows Indonesian $kind consent and exact target details without acting", (entry) => {
  const { review, onCancel, onConfirm } = renderReview(entry);
  expect(within(review).getByText("desktop-linux-test-daemon")).toBeTruthy();
  expect(within(review).getByText(entry.image ?? (entry.kind === "volume" ? "customer-data-vol" : "isolated-net"))).toBeTruthy();
  if (entry.registry) expect(within(review).getByText(entry.registry)).toBeTruthy();
  if (entry.previousImage) expect(within(review).getByText(entry.previousImage)).toBeTruthy();
  if (entry.kind === "build") expect(within(review).getByText("sha256:dockerfile-hash")).toBeTruthy();
  const normalizedText = (review.textContent ?? "").replace(/\s+/g, " ").trim().toLowerCase();
  for (const detail of entry.details) {
    const normalizedDetail = detail.replace(/\s+/g, " ").trim().toLowerCase();
    expect(normalizedText).toContain(normalizedDetail);
  }
  expect(onCancel).not.toHaveBeenCalled();
  expect(onConfirm).not.toHaveBeenCalled();
});

it.each(cases)("runs only the selected localized $kind callback", (entry) => {
  const { review, onCancel, onConfirm } = renderReview(entry);
  fireEvent.click(within(review).getByRole("button", { name: "Batalkan tinjauan" }));
  expect(onCancel).toHaveBeenCalledTimes(1);
  expect(onConfirm).not.toHaveBeenCalled();
  fireEvent.click(within(review).getByRole("button", { name: entry.confirm }));
  expect(onConfirm).toHaveBeenCalledTimes(1);
});

it.each(cases)("blocks both $kind actions while busy", (entry) => {
  const { review, onCancel, onConfirm } = renderReview(entry, true);
  const cancel = within(review).getByRole("button", { name: "Batalkan tinjauan" }) as HTMLButtonElement;
  const confirm = within(review).getByRole("button", { name: entry.confirm }) as HTMLButtonElement;
  expect(cancel.disabled).toBe(true);
  expect(confirm.disabled).toBe(true);
  fireEvent.click(cancel);
  fireEvent.click(confirm);
  expect(onCancel).not.toHaveBeenCalled();
  expect(onConfirm).not.toHaveBeenCalled();
});
