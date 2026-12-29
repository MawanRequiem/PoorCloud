import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { EnvironmentFileUpdate } from "./EnvironmentFileUpdate";
import { PickEnvironmentUpdate } from "../../wailsjs/go/main/App";
import { LangProvider } from "../i18n";

vi.mock("../../wailsjs/go/main/App", () => ({ PickEnvironmentUpdate: vi.fn() }));

const props = { projectID: "project-1", serviceID: "service-1", revision: 12, keys: ["APP_MODE", "REGION"], disabled: false };
const renderLocalized = (lang: "en" | "id" = "en", overrides: Partial<typeof props> = {}) => {
  localStorage.setItem("lc-lang", lang);
  return render(<LangProvider><EnvironmentFileUpdate {...props} {...overrides} /></LangProvider>);
};

beforeEach(() => { vi.resetAllMocks(); });
const deferred = <T,>() => Promise.withResolvers<T>();

describe("EnvironmentFileUpdate", () => {
  it("passes the saved key and revision to the native picker", async () => {
    vi.mocked(PickEnvironmentUpdate).mockResolvedValue(true);
    renderLocalized();
    fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "APP_MODE" } });
    fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
    expect(PickEnvironmentUpdate).toHaveBeenCalledWith("project-1", "service-1", "APP_MODE", 12);
    expect(await screen.findByRole("status")).toBeTruthy();
  });

  it("treats native cancellation as no success", async () => {
    vi.mocked(PickEnvironmentUpdate).mockResolvedValue(false);
    renderLocalized();
    fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "REGION" } });
    fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
    await waitFor(() => expect(PickEnvironmentUpdate).toHaveBeenCalledWith("project-1", "service-1", "REGION", 12));
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows a safe refusal error", async () => {
    vi.mocked(PickEnvironmentUpdate).mockRejectedValue(new Error("private path /secret/.env"));
    renderLocalized();
    fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "REGION" } });
    fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).not.toContain("/secret/.env");
    expect(alert.textContent).toBeTruthy();
  });

  it("clears success when the saved revision changes", async () => {
    vi.mocked(PickEnvironmentUpdate).mockResolvedValue(true);
    const view = renderLocalized();
    fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "APP_MODE" } });
    fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
    await screen.findByRole("status");
    view.rerender(<LangProvider><EnvironmentFileUpdate {...props} revision={13} /></LangProvider>);
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("keeps disabled and empty-key controls unavailable", () => {
    const { rerender } = renderLocalized("en", { disabled: true });
    expect(screen.getByRole("combobox", { name: "Saved service variable" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Update selected .env key…" }).hasAttribute("disabled")).toBe(true);
    rerender(<LangProvider><EnvironmentFileUpdate {...props} keys={[]} /></LangProvider>);
    expect(screen.getByRole("combobox", { name: "Saved service variable" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Update selected .env key…" }).hasAttribute("disabled")).toBe(true);
    expect(PickEnvironmentUpdate).not.toHaveBeenCalled();
  });

  it("updates an Indonesian saved key and exposes localized accessible success", async () => {
    vi.mocked(PickEnvironmentUpdate).mockResolvedValue(true);
    renderLocalized("id");
    fireEvent.change(screen.getByRole("combobox", { name: "Variabel layanan tersimpan" }), { target: { value: "REGION" } });
    fireEvent.click(screen.getByRole("button", { name: "Perbarui kunci .env yang dipilih…" }));
    expect(PickEnvironmentUpdate).toHaveBeenCalledWith("project-1", "service-1", "REGION", 12);
    expect((await screen.findByRole("status")).textContent).toBe("File lingkungan berhasil diperbarui.");
  });
it("preserves a pending request across equivalent keys, then clears on the next revision", async () => {
const request = deferred<boolean>();
vi.mocked(PickEnvironmentUpdate).mockReturnValue(request.promise);
const view = renderLocalized();
fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "APP_MODE" } });
fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
view.rerender(<LangProvider><EnvironmentFileUpdate {...props} keys={[...props.keys]} /></LangProvider>);
expect((screen.getByRole("combobox", { name: "Saved service variable" }) as HTMLSelectElement).value).toBe("APP_MODE");
expect((screen.getByRole("button", { name: "Update selected .env key…" }) as HTMLButtonElement).disabled).toBe(true);
expect(PickEnvironmentUpdate).toHaveBeenCalledTimes(1);
await act(async () => { request.resolve(true); await request.promise; });
expect(await screen.findByRole("status")).toBeTruthy();
view.rerender(<LangProvider><EnvironmentFileUpdate {...props} revision={13} keys={[...props.keys]} /></LangProvider>);
expect(screen.queryByRole("status")).toBeNull();
expect((screen.getByRole("combobox", { name: "Saved service variable" }) as HTMLSelectElement).value).toBe("");
});
it("ignores a pending request after revision changes and restores control when it resolves", async () => {
const request = deferred<boolean>();
vi.mocked(PickEnvironmentUpdate).mockReturnValue(request.promise);
const view = renderLocalized();
fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "APP_MODE" } });
fireEvent.click(screen.getByRole("button", { name: "Update selected .env key…" }));
view.rerender(<LangProvider><EnvironmentFileUpdate {...props} revision={13} /></LangProvider>);
expect((screen.getByRole("combobox", { name: "Saved service variable" }) as HTMLSelectElement).disabled).toBe(true);
expect((screen.getByRole("button", { name: "Update selected .env key…" }) as HTMLButtonElement).disabled).toBe(true);
expect(screen.queryByRole("status")).toBeNull();
await act(async () => { request.resolve(true); await request.promise; });
expect(screen.queryByRole("status")).toBeNull();
expect((screen.getByRole("button", { name: "Update selected .env key…" }) as HTMLButtonElement).disabled).toBe(true);
expect((screen.getByRole("combobox", { name: "Saved service variable" }) as HTMLSelectElement).disabled).toBe(false);
fireEvent.change(screen.getByRole("combobox", { name: "Saved service variable" }), { target: { value: "APP_MODE" } });
expect((screen.getByRole("button", { name: "Update selected .env key…" }) as HTMLButtonElement).disabled).toBe(false);
expect(screen.queryByRole("status")).toBeNull();
});
});
