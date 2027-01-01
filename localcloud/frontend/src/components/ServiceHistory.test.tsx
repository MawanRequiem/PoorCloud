import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ServiceHistory } from "./ServiceHistory";
import { core } from "../../wailsjs/go/models";

const rollup = (mean: number, peak: number, coverageMS: number) => ({ mean, peak, coverageMS });
const history = core.ServiceHistory.createFrom({
  fiveMinutes: [
    { startMS: 1000, cpu: rollup(0, 0, 0), memory: rollup(0, 0, 0) },
    { startMS: 2000, cpu: rollup(125, 200, 1000), memory: rollup(120, 300, 1000) },
  ],
  oneHour: [
    { startMS: 1000, cpu: rollup(50, 75, 1000), memory: rollup(200, 250, 1000) },
  ],
  twentyFourHours: [
    { startMS: 2000, cpu: rollup(80, 100, 60000), memory: rollup(300, 350, 60000) },
  ],
  sevenDays: [],
});

describe("ServiceHistory", () => {
  it("shows >100% CPU, explicit unavailable gaps, and named window buckets", async () => {
    render(<ServiceHistory serviceID="api" history={history} />);
    const historySection = screen.getByRole("region", { name: "api service history" });
    const rows = await within(historySection).findAllByRole("listitem");
expect(rows[1].textContent).toContain("CPU 125.0% mean · 200.0% peak");
expect(rows[0].textContent).toContain("CPU Unavailable");
expect(rows[0].textContent).toContain("RAM Unavailable");
    fireEvent.click(within(historySection).getByRole("button", { name: "7 days" }));
    expect(within(historySection).getByRole("button", { name: "7 days" }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByText("No measured intervals in this range.")).toBeTruthy();
    fireEvent.click(within(historySection).getByRole("button", { name: "1 hour" }));
    expect(within(historySection).getByRole("listitem").textContent).toContain("CPU 50.0% mean · 75.0% peak");
    fireEvent.click(within(historySection).getByRole("button", { name: "24 hours" }));
    expect(within(historySection).getByRole("listitem").textContent).toContain("RAM 300MB mean · 350MB peak");
  });
});
