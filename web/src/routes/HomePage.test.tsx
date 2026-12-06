import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { HomePage } from "./HomePage";

describe("HomePage", () => {
  it("zeigt den Produktnamen als Überschrift", () => {
    render(<HomePage />);
    expect(
      screen.getByRole("heading", { level: 1, name: "DaemonicaRMM" }),
    ).toBeDefined();
  });
});
