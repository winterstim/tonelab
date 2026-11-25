import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { App } from "@/App";
import { world } from "@/test/fake";

async function openSettings() {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole("textbox", { name: "Command" });
    await user.click(screen.getByRole("button", { name: "Settings" }));
    await screen.findByRole("button", { name: "Save" });
    return user;
}

test("saving sends the form and never a key it did not type", async () => {
    world.apiKey = "tl_secret";
    const user = await openSettings();
    expect(await screen.findByText(/A key is saved/)).toBeInTheDocument();
    const key = screen.getByLabelText(/^API key/);
    expect(key).toHaveValue("");

    await user.clear(screen.getByLabelText("Model"));
    await user.type(screen.getByLabelText("Model"), "gpt-oss-20b");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    expect(world.saves).toHaveLength(1);
    expect(world.saves[0].settings.Model).toBe("gpt-oss-20b");
    expect(world.saves[0].apiKey).toBe("");
    expect(world.apiKey).toBe("tl_secret");
});

test("a saved key can be removed on purpose, and the choice taken back", async () => {
    world.apiKey = "tl_secret";
    const user = await openSettings();
    await screen.findByText(/A key is saved/);
    await user.click(screen.getByRole("button", { name: "Remove the saved API key" }));
    expect(screen.getByText(/will be removed when you save/)).toBeInTheDocument();
    expect(screen.getByLabelText(/^API key/)).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Keep the saved API key" }));
    expect(screen.getByText(/A key is saved/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Remove the saved API key" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    expect(world.saves[0].settings.DropAPIKey).toBe(true);
    expect(world.apiKey).toBe("");
    expect(await screen.findByText(/No key saved/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /saved API key/ })).not.toBeInTheDocument();
});

test("a refused save shows the reason and keeps the edits", async () => {
    const user = await openSettings();
    await user.clear(screen.getByLabelText(/^Endpoint/));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("The endpoint cannot be empty.")).toHaveClass("text-destructive");
    expect(screen.getByLabelText(/^Endpoint/)).toHaveValue("");
});

test("half-typed edits survive a look at the chat", async () => {
    const user = await openSettings();
    await user.type(screen.getByLabelText("Model"), "9");
    await user.click(screen.getByRole("button", { name: "Start a new conversation" }));
    await user.click(screen.getByRole("button", { name: "Settings" }));
    expect(screen.getByLabelText("Model")).toHaveValue("bonsai-tonelab:latest9");
});

test("the theme applies at once and is saved", async () => {
    const user = await openSettings();
    await user.click(screen.getByRole("button", { name: "dark" }));
    expect(document.documentElement.dataset.theme).toBe("dark");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Saved.");
    expect(world.saves[0].settings.Theme).toBe("dark");
});

test("search fields show only when a provider is chosen", async () => {
    const user = await openSettings();
    expect(screen.queryByLabelText(/Search API key/)).not.toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Provider"), "brave");
    expect(screen.getByLabelText(/Search API key/)).toBeInTheDocument();
});

test("the app can be added to the MCP hosts on this machine, and taken out", async () => {
    world.hosts = { "Claude Desktop": false, Codex: false };
    const user = await openSettings();
    await user.click(screen.getByRole("button", { name: "Add to these apps" }));
    const apps = await screen.findByRole("list", { name: "Apps" });
    expect(within(apps).getByText(/added to Claude Desktop/)).toBeInTheDocument();
    expect(world.hosts).toEqual({ "Claude Desktop": true, Codex: true });

    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(await within(screen.getByRole("list", { name: "Apps" })).findByText(/removed from Codex/)).toBeInTheDocument();
    expect(world.hosts).toEqual({ "Claude Desktop": false, Codex: false });
});

test("a machine with no MCP host says nothing was set up rather than failing", async () => {
    const user = await openSettings();
    await user.click(screen.getByRole("button", { name: "Add to these apps" }));
    expect(await screen.findByText("None of these apps is on this computer.")).toBeInTheDocument();
});
