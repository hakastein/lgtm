declare module "lgtm" {
  /** Reserved outcome name for routing a task to another workflow. */
  export const REROUTED: "rerouted";

  /** Transition guard returned by {@link limit} capping how many times an edge may fire between gate decisions. */
  export interface LimitGuard {
    readonly max: number;
  }

  /** A file the agent reads, returned by {@link file}; resolved from the repository, then `lgtm/` in skill-dirs. */
  export interface FileRef {
    readonly path: string;
  }

  /** Builder passed to role, slot and gate callbacks to compose a brief. */
  export interface Brief {
    /** Appends an inline instruction; a {@link FileRef} appends a file the agent reads, in the same ordered list. */
    addInstruction(text: string): this;
    addInstruction(file: FileRef): this;
    /** Agent launches only. */
    addSkill(name: string): this;
    /** Empty entries are ignored. */
    addAttachment(paths: string | Array<string | null | undefined> | null | undefined): this;
    /** Agent launches only. */
    setSoul(path: string): this;
    /** Runs a program from allowed-programs once when the task enters the step, without a shell; its output file is listed under the brief's commands. */
    addCommand(program: string, args?: string[]): this;

    /** A note to the orchestrator on how to start the launch, never copied into the brief. Agent launches only. */
    addLaunchInstruction(text: string): this;
    /** A helper launched by this agent, reporting back to it. Agent launches only. */
    addHelper(role: Role, fn?: string | ((b: Brief, task: Task) => void)): this;
    /** Every launch gets a fresh agent; resume, at the owner's explicit request, continues the last kept agent of the role instead. inWorkflow looks only within the current visit of the nested workflow. Agent launches only. */
    resume(role: Role | string, opts?: { inWorkflow?: boolean }): this;
    /** The owner talks to the agent directly. Agent launches only. */
    setInteractive(): this;
    /** Drops everything added to the brief so far except helpers. */
    clear(): this;
    /** Drops the helpers added so far (for example by the role's initializer). */
    clearHelpers(): this;
  }

  /** Recorded launch report entry on a completed visit in {@link Task.history}. */
  export interface HistoryReport {
    readonly seq: number;
    readonly slot: string;
    readonly attempt: number;
    readonly role: string;
    /** The launch's model, followed by its effort when `models` sets one: `opus high`. */
    readonly model?: string;
    readonly brief?: string;
    readonly answer?: string;
    readonly outcome?: string;
    readonly reason?: string;
    readonly reroute?: string;
    readonly superseded?: boolean;
  }

  /** Completed step visit recorded in {@link Task.history}. */
  export interface HistoryEntry {
    readonly step: string;
    readonly round: number;
    /** The outcome the step ended with; "moved" when the orchestrator moved the task by hand. */
    readonly outcome: string;
    readonly entered: string;
    readonly left: string;
    readonly edges?: ReadonlyArray<{ readonly from: string; readonly transitionIdx: number; readonly to: string }>;
    readonly reports?: ReadonlyArray<HistoryReport>;
  }

  /** Read-only snapshot of the running task passed to callbacks and guards. */
  export interface Task {
    readonly id: string;
    readonly workflow: string;
    readonly reason: string;
    readonly step: string;
    readonly round: number;
    readonly repo: string;
    readonly runDir: string;
    readonly worktree: string;
    readonly taskFile: string;
    readonly history: ReadonlyArray<HistoryEntry>;
    /** Returns active non-superseded answer paths, optionally of one step, ordered by visit, slot and per-slot sequence. */
    answers(step?: string): string[];
    /** Returns the last active answer path of the step in visit, slot and per-slot sequence order, or null if none exists. */
    lastAnswer(step: string): string | null;
  }

  /** Reported outcome of one launch of the current step. */
  export interface LaunchOutcome {
    readonly slot: string;
    readonly role: string;
    /** The launch's model, followed by its effort when `models` sets one: `opus high`. */
    readonly model: string;
    readonly outcome: string;
    readonly answer: string;
    readonly reroute: string;
  }

  /** Outcome queries over a set of launch reports. */
  export interface SubResults {
    readonly outcomes: ReadonlyArray<LaunchOutcome>;
    all(outcome: string): boolean;
    any(outcome: string): boolean;
    none(outcome: string): boolean;
    count(outcome: string): number;
  }

  /** Outcome queries passed to transition predicates of an agent step. */
  export interface Results extends SubResults {
    /** Narrows the results to launches of a slot name first (even when passed a {@link Role}), then of a role name; throws if neither is on this step. */
    of(slotOrRole: Role | string): SubResults;
  }

  /** Reusable role with an optional brief initializer. */
  export class Role {
    readonly name: string;
    /** The name must be a valid path segment. */
    constructor(name: string, init?: (b: Brief, task: Task) => void);
    slot(fn?: string | ((b: Brief, task: Task) => void)): Slot;
  }

  /** A role seated in a step, created by {@link Role.slot}. */
  export interface Slot {
    /** Names the slot; distinguishes two slots of one role in a step. */
    as(name: string): this;
    addOutcome(name: string, meaning: string): this;
    addHelper(role: Role, fn?: string | ((b: Brief, task: Task) => void)): this;
  }

  /** An agent step: one or more slots launched in parallel. */
  export class Step {
    constructor(...slots: Slot[]);
  }

  /** A gate: the owner decides with one of its outcomes. Its brief takes instructions, attachments and commands. */
  export class Gate {
    constructor(fn?: string | ((b: Brief, task: Task) => void));
    addOutcome(name: string, meaning: string): this;
  }

  /** Optional guard or diagram label passed after the condition in {@link Workflow.addTransition}. */
  export type Guard = LimitGuard | ((task: Task) => boolean) | string;

  /** A workflow, top-level or nested in another as a step. */
  export class Workflow {
    readonly name: string;
    constructor(name: string);
    /** Sets the task worktree path template (supporting {id}) or resolver callback. Top-level workflow only. */
    setWorktree(template: string | ((task: Task) => string)): this;
    /** Adds an agent step, a gate or a nested workflow under a unique name. */
    addStep(name: string, step: Step | Gate | Workflow): this;
    addExit(name: string): this;
    setStartStep(name: string): this;
    /** Adds an ordered transition matching an outcome or a predicate, with optional limit, task guards and diagram label. Predicates are allowed on agent steps only; {@link limit} is refused on gates. */
    addTransition(from: string, to: string, when: string | ((r: Results) => boolean), ...guards: Guard[]): this;
  }

  /** Creates a {@link LimitGuard} capping how many times a transition may fire since the last gate decision. */
  export function limit(n: number): LimitGuard;
  /** Creates a {@link FileRef} for {@link Brief.addInstruction}. */
  export function file(path: string): FileRef;
}
