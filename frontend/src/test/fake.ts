// A stand-in for the three Wails services, shaped like the backend the
// window really talks to. It is asynchronous the way the real one is, it
// hands back null where a Go slice with nothing in it crosses as null, and
// it refuses what the backend refuses. A fake kinder than the backend is
// worse than none, so each behaviour here mirrors one in internal/app.
import type {

    AgentError,
    AgentResponse,
    ChatMessage,
    Conversation,
    ConversationSummary,
    DAWStatus,
    HostSetup,
    JournalEntry,
    PlannedCall,
    Settings,
    SettingsResult,
} from "../../bindings/github.com/winterstim/tonelab/internal/app/models";

const noUsage = { UsageCalls: 0, Cost: 0, CostKnown: false, SessionCost: 0, SessionCostKnown: false };

type Thread = Conversation & { Messages: ChatMessage[] };

// What the next command should do, set by the test that sends it.
export interface Scripted {
    reply?: string;
    plan?: PlannedCall[];
    changed?: AgentResponse["Changed"];
    error?: AgentError;
    // Held open until the test releases it, for anything that watches a
    // turn in flight.
    hold?: Promise<void>;
}

export const world = {
    threads: [] as Thread[],
    active: "",
    journal: [] as JournalEntry[],
    settings: null as unknown as Settings,
    apiKey: "",
    searchKey: "",
    saves: [] as { settings: Settings; apiKey: string; searchKey: string }[],
    daw: { Connected: true, Detail: "Feedback seen 1s ago" } as DAWStatus,
    next: {} as Scripted,
    stopped: 0,
    undone: 0,
    plan: null as PlannedCall[] | null,
    // Which MCP hosts are on this machine, and which have Tonelab added.
    hosts: {} as Record<string, boolean>,
};

let ids = 0;

export function reset() {
    ids = 0;
    world.threads = [];
    world.active = "";
    world.journal = [];
    world.settings = {
        BaseURL: "http://localhost:11434/v1",
        Model: "bonsai-tonelab:latest",
        APIKeySet: false,
        DropAPIKey: false,
        DAWBackend: "flstudio",
        DAWAvailable: ["flstudio"],
        PreviewByDefault: false,
        Theme: "system",
        SearchProvider: "",
        SearchURL: "",
        SearchKeySet: false,
        DropSearchKey: false,
        SearchAvailable: ["brave", "searxng"],
    };
    world.apiKey = "";
    world.searchKey = "";
    world.saves = [];
    world.daw = { Connected: true, Detail: "Feedback seen 1s ago" };
    world.next = {};
    world.stopped = 0;
    world.undone = 0;
    world.plan = null;
    world.hosts = {};
}

reset();

// Go's empty slice crosses the bridge as null; the window has to cope.
const orNull = <T>(list: T[]): T[] | null => (list.length === 0 ? null : list);

const tick = () => new Promise<void>((done) => setTimeout(done, 0));

function current(): Thread {
    let thread = world.threads.find((t) => t.ID === world.active);
    if (!thread) {
        thread = { ID: `c${++ids}`, Title: "New conversation", Started: new Date().toISOString(), Messages: [] };
        world.threads.unshift(thread);
        world.active = thread.ID;
    }
    return thread;
}

function outward(thread: Thread): Conversation {
    return { ...thread, Messages: orNull(thread.Messages) };
}

function summaries(): ConversationSummary[] {
    return world.threads.map((t) => ({ ID: t.ID, Title: t.Title, Active: t.ID === world.active }));
}

async function turn(text: string, preview: boolean): Promise<AgentResponse> {
    await tick();
    const thread = current();
    const script = world.next;
    world.next = {};
    if (thread.Title === "New conversation") {
        thread.Title = text.length > 40 ? `${text.slice(0, 40)}…` : text;
    }
    thread.Messages.push({ From: "you", Text: text, Changed: null, Plan: null, Error: null });
    if (script.hold) await script.hold;

    const response: AgentResponse = {
        Message: script.reply ?? "Done.",
        Conversation: thread.ID,
        Steps: null,
        Plan: preview ? orNull(script.plan ?? []) : null,
        Changed: preview ? null : (script.changed ?? null),
        Error: script.error ?? null,
        ...noUsage,
    };
    world.plan = preview ? (script.plan ?? null) : null;
    thread.Messages.push({
        From: "tonelab",
        Text: response.Message,
        Changed: response.Changed,
        Plan: response.Plan,
        Error: response.Error,
    });
    world.journal.unshift({
        At: "12:00",
        Command: text,
        Answer: response.Message,
        Steps: null,
        Error: response.Error,
        Preview: preview,
    });
    return response;
}

export const AgentService = {
    SendCommand: (text: string) => turn(text, false),
    PreviewCommand: (text: string) => turn(text, true),
    async ApplyPlan(): Promise<AgentResponse> {
        await tick();
        const thread = current();
        if (!world.plan) {
            return { Message: "", Conversation: thread.ID, Steps: null, Plan: null, Changed: null, Error: { Code: "no_plan", Message: "There is no plan to apply." }, ...noUsage };
        }
        world.plan = null;
        const response: AgentResponse = { Message: "Applied.", Conversation: thread.ID, Steps: null, Plan: null, Changed: world.next.changed ?? null, Error: null, ...noUsage };
        world.next = {};
        thread.Messages.push({ From: "tonelab", Text: response.Message, Changed: response.Changed, Plan: null, Error: null });
        return response;
    },
    async Stop(): Promise<AgentResponse> {
        await tick();
        world.stopped++;
        return { Message: "", Conversation: "", Steps: null, Plan: null, Changed: null, Error: null, ...noUsage };
    },
    async Undo(): Promise<AgentResponse> {
        await tick();
        world.undone++;
        const thread = current();
        const message = "The DAW reversed its last change.";
        thread.Messages.push({ From: "tonelab", Text: message, Changed: null, Plan: null, Error: null });
        return { Message: message, Conversation: thread.ID, Steps: null, Plan: null, Changed: null, Error: null, ...noUsage };
    },
    async Forget(): Promise<AgentResponse> {
        await tick();
        return { Message: "", Conversation: "", Steps: null, Plan: null, Changed: null, Error: null, ...noUsage };
    },
    async GetDAWStatus(): Promise<DAWStatus> {
        await tick();
        return { ...world.daw };
    },
    async History(): Promise<JournalEntry[] | null> {
        await tick();
        return orNull(world.journal);
    },
    async Conversations(): Promise<ConversationSummary[] | null> {
        await tick();
        return orNull(summaries());
    },
    async CurrentConversation(): Promise<Conversation> {
        await tick();
        return outward(current());
    },
    async StartConversation(): Promise<Conversation> {
        await tick();
        // As the backend: an empty thread is already the new conversation.
        const empty = world.threads.find((t) => t.Messages.length === 0);
        world.active = empty ? empty.ID : "";
        return outward(current());
    },
    async OpenConversation(id: string): Promise<Conversation> {
        await tick();
        const thread = world.threads.find((t) => t.ID === id);
        if (!thread) throw new Error("no such conversation");
        world.active = id;
        return outward(thread);
    },
    async RenameConversation(id: string, name: string): Promise<AgentResponse> {
        await tick();
        const thread = world.threads.find((t) => t.ID === id);
        if (thread) thread.Title = name;
        return { Message: "", Conversation: id, Steps: null, Plan: null, Changed: null, Error: null, ...noUsage };
    },
    async DeleteConversation(id: string): Promise<Conversation> {
        await tick();
        world.threads = world.threads.filter((t) => t.ID !== id);
        if (world.active === id) world.active = world.threads[0]?.ID ?? "";
        return outward(current());
    },
};

export const SettingsService = {
    async Get(): Promise<Settings> {
        await tick();
        return { ...world.settings, APIKeySet: world.apiKey !== "", SearchKeySet: world.searchKey !== "" };
    },
    async Save(incoming: Settings, apiKey: string, searchKey: string): Promise<SettingsResult> {
        await tick();
        world.saves.push({ settings: incoming, apiKey, searchKey });
        if (incoming.BaseURL.trim() === "") {
            return { Saved: false, RestartNeeded: false, Message: "", Error: { Code: "invalid_settings", Message: "The endpoint cannot be empty." } };
        }
        const restart = incoming.DAWBackend !== world.settings.DAWBackend;
        world.settings = { ...world.settings, ...incoming };
        if (incoming.DropAPIKey) world.apiKey = "";
        if (apiKey !== "") world.apiKey = apiKey;
        if (incoming.DropSearchKey) world.searchKey = "";
        if (searchKey !== "") world.searchKey = searchKey;
        if (world.searchKey === "" && world.settings.SearchProvider !== "" && !world.settings.SearchURL) {
            world.settings.SearchProvider = "";
        }
        return {
            Saved: true,
            RestartNeeded: restart,
            Message: restart ? "Saved. The DAW settings apply after a restart." : "Saved.",
            Error: null,
        };
    },
};

// Every host the backend knows is reported, each one not on the machine
// as not found, which is how the backend answers too.
const knownHosts = ["Claude Desktop", "Claude Code", "Codex", "Cursor"];

function setHosts(added: boolean, verb: string): HostSetup[] {
    return knownHosts.map((Host) => {
        if (!(Host in world.hosts)) return { Host, Done: false, Detail: "not found on this machine" };
        world.hosts[Host] = added;
        return { Host, Done: true, Detail: `${verb} ${Host}` };
    });
}

export const MCPService = {
    async Install(): Promise<HostSetup[] | null> {
        await tick();
        return setHosts(true, "added to");
    },
    async Remove(): Promise<HostSetup[] | null> {
        await tick();
        return setHosts(false, "removed from");
    },
};

// Reachable from the browser console when the window is served against
// the fake, to script the next reply while looking at it.
declare global {
    interface Window { world?: typeof world }
}
if (typeof window !== "undefined") window.world = world;
