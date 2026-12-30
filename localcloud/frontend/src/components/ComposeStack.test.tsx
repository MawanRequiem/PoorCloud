import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { ComposeStack } from "./ComposeStack";
import { LangProvider } from "../i18n";
import { projects } from "../../wailsjs/go/models";

beforeEach(() => {
  localStorage.setItem("lc-lang", "id");
});

afterEach(() => {
  localStorage.removeItem("lc-lang");
});

const makeStack = (overrides: Partial<projects.DockerObject> = {}) => projects.DockerObject.createFrom({
  id: "stack-id",
  name: "compose-app",
  kind: "compose",
  daemon: "desktop-linux",
  status: "stopped",
  linkedProjects: 0,
  owned: true,
  ...overrides,
});

const renderStack = (stack: projects.DockerObject, onAction = vi.fn().mockResolvedValue(undefined)) => ({
  onAction,
  ...render(<LangProvider><ComposeStack stack={stack} onAction={onAction} /></LangProvider>),
});

it("localizes stack identity, start confirmation, cancellation, and submits the unchanged stack with raw action", async () => {
  const stack = makeStack();
  const { onAction } = renderStack(stack);
  const region = screen.getByRole("region", { name: "Stack Compose compose-app" });
  expect(within(region).getByText("compose-app")).toBeTruthy();
  expect(within(region).getByText(/desktop-linux/)).toBeTruthy();
  fireEvent.click(within(region).getByRole("button", { name: "Jalankan stack" }));
  const dialog = screen.getByRole("alertdialog", { name: "Jalankan stack Compose?" });
  expect(within(dialog).getByText(/compose-app/)).toBeTruthy();
  expect(within(dialog).getByText(/desktop-linux/)).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "Batal" }));
  expect(onAction).not.toHaveBeenCalled();
  fireEvent.click(within(region).getByRole("button", { name: "Jalankan stack" }));
  const confirmation = screen.getByRole("alertdialog", { name: "Jalankan stack Compose?" });
  fireEvent.click(within(confirmation).getByRole("button", { name: /jalankan/i }));
  expect(onAction).toHaveBeenCalledWith(stack, "start");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
});

it("localizes stop confirmation and submits the unchanged stack with raw stop action", async () => {
  const stack = makeStack({ status: "running" });
  const { onAction } = renderStack(stack);
  const region = screen.getByRole("region", { name: "Stack Compose compose-app" });
  fireEvent.click(within(region).getByRole("button", { name: "Hentikan stack" }));
  const dialog = screen.getByRole("alertdialog", { name: "Hentikan stack Compose?" });
  expect(within(dialog).getByText(/desktop-linux/)).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: /hentikan/i }));
  expect(onAction).toHaveBeenCalledWith(stack, "stop");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
});

it("shows localized processing state and prevents duplicate stack actions", async () => {
  const stack = makeStack();
  let releaseAction!: () => void;
  const actionPromise = new Promise<void>((resolve) => { releaseAction = resolve; });
  const onAction = vi.fn(() => actionPromise);
  renderStack(stack, onAction);
  const region = screen.getByRole("region", { name: "Stack Compose compose-app" });

  fireEvent.click(within(region).getByRole("button", { name: "Jalankan stack" }));
  const dialog = screen.getByRole("alertdialog", { name: "Jalankan stack Compose?" });
  const confirm = within(dialog).getByRole("button", { name: /jalankan/i });
  fireEvent.click(confirm);
  expect(onAction).toHaveBeenCalledTimes(1);
  expect(within(dialog).getByRole("button", { name: "Sedang diproses…" })).toBeTruthy();
  fireEvent.click(confirm);
  expect(onAction).toHaveBeenCalledTimes(1);

  releaseAction();
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
});

it("shows localized linked-project and missing-status fallbacks, disabling linked stacks", () => {
  const stack = makeStack({ status: "", linkedProjects: 2 });
  renderStack(stack);
  const region = screen.getByRole("region", { name: "Stack Compose compose-app" });
  expect(within(region).getByText("Tidak tersedia saat tertaut ke 2 proyek.")).toBeTruthy();
  expect(within(region).getByText(/Status tidak tersedia/)).toBeTruthy();
  expect((within(region).getByRole("button", { name: "Jalankan stack" }) as HTMLButtonElement).disabled).toBe(true);
});
