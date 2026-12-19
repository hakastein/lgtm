declare module "lgtm" {
  /** Reserved outcome name for routing a task to another workflow. */
  export const REROUTED: "rerouted";

  /** Transition guard returned by {@link limit} capping how many times an edge may fire between owner decisions. */
  export interface LimitGuard {
    readonly max: number;
  }

  /** Return value of {@link reroute} used by State.code steps to exit through REROUTED with a target workflow. */
  export interface RerouteResult {
    readonly outcome: "rerouted";
    readonly workflow: string;
  }

  /** Reference to a role's previous brief, returned by {@link Task.lastBrief} and passed to {@link Brief.continue}. */
  export interface BriefRef {
    readonly role: string;
    readonly inGroup: boolean;
    readonly path: string;
    /** Returns the resolved brief path string, or an empty string if none exists yet. */
    toString(): string;
  }

  /** Builder passed to role and step instruction callbacks to compose a launch brief. */
  export interface Brief {
    /** Appends a role, step, or reference file path to read (resolved via repo or skill-dirs). */
    read(path: string): this;
    /** Sets the persona/voice file path for this launch (emitted separately from read). */
    soul(path: string): this;
    /** Appends an inline instruction line to the brief; null, undefined, and empty strings are ignored. */
    say(text?: string | null): this;
    /** Adds a skill name that the agent must load before starting. */
    skill(name: string): this;
    /** Attaches one or more file paths (such as prior answers); null, undefined, and empty entries are ignored. */
    attach(pathOrPaths: string | null | undefined | Array<string | null | undefined>): this;
    /** Marks this launch as a CLI command role; {brief} is substituted with the brief path at runtime. */
    command(cmd: string): this;
    /** Keeps and continues an agent session from a {@link BriefRef} (per live model) or an explicit brief path. */
    continue(refOrPath: BriefRef | string): this;
    /** Marks this launch as an interactive session where the owner communicates with the agent directly. */
    interactive(): this;
    /** Adds a helper role launched alongside this assignment that reports back to its parent role. */
    helper(role: Role, instructionOrFn?: string | ((brief: Brief, task: Task) => void)): this;
    /** Resets all instructions, soul, command, continuation, interactive flag, and items accumulated on this brief. */
    clear(): this;
    /** Removes all helpers previously attached to this brief (for example by the role initializer). */
    clearHelpers(): this;
  }

  /** Recorded launch report entry on a completed visit in {@link Task.history}. */
  export interface HistoryReport {
    readonly seq: number;
    readonly slot: string;
    readonly attempt: number;
    readonly role: string;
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
    readonly outcome: string;
    readonly entered: string;
    readonly left: string;
    readonly edges?: ReadonlyArray<{ readonly from: string; readonly transitionIdx: number; readonly to: string }>;
    readonly reports?: ReadonlyArray<HistoryReport>;
  }

  /** Read-only snapshot of the running task passed to callbacks, guards, and code steps. */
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
    readonly data: Readonly<Record<string, string>>;
    /** Returns active non-superseded answer paths, optionally filtered to a single step, ordered by visit, assignment, and per-slot sequence. */
    answers(step?: string): string[];
    /** Returns the last active answer path for the given step in visit, assignment, and per-slot sequence order (not report wall-clock time), or null if none exists. */
    lastAnswer(step: string): string | null;
    /** Returns a {@link BriefRef} for the role's most recent kept brief (set inGroup to scope to the current nested machine). */
    lastBrief(roleOrName: Role | string, opts?: { inGroup?: boolean }): BriefRef;
    /** Reads a persisted key-value string from task data, or undefined if unset. */
    get(key: string): string | undefined;
    /** Persists a key-value string on the task (pass null or undefined to delete). Allowed only inside State.code. */
    set(key: string, value: string | null | undefined): void;
  }

  /** Reported outcome for a single launch in the current step. */
  export interface LaunchOutcome {
    readonly slot: string;
    readonly role: string;
    readonly model: string;
    readonly outcome: string;
    readonly answer: string;
    readonly reroute: string;
  }

  /** Outcome query helpers over a set of launch reports. */
  export interface SubResults {
    readonly outcomes: ReadonlyArray<LaunchOutcome>;
    /** Returns true when every launch in this set reported the given outcome. */
    all(outcome: string): boolean;
    /** Returns true when at least one launch in this set reported the given outcome. */
    any(outcome: string): boolean;
    /** Returns true when no launch in this set reported the given outcome. */
    none(outcome: string): boolean;
    /** Returns the number of launches in this set that reported the given outcome. */
    count(outcome: string): number;
  }

  /** Outcome query interface passed to multi-assignment transition predicates. */
  export interface Results extends SubResults {
    /** Narrows the results view to launches matching a slot name first (even when passed a {@link Role}), falling back to role name only if no slot matches; throws if neither exists on this step. */
    of(slotOrRole: Role | string): SubResults;
  }

  /** Execution options for {@link Sh} calls inside State.code steps. */
  export interface ShOptions {
    cwd?: string;
    check?: boolean;
  }

  /** Captured output and exit status from a {@link Sh} command invocation. */
  export interface ShResult {
    readonly stdout: string;
    readonly stderr: string;
    readonly exitCode: number;
  }

  /** Allowed-program runner passed to State.code callbacks; invokes executables directly without a shell. */
  export interface Sh {
    /** Runs an allowed program with args and returns stdout, stderr, and exitCode. */
    (program: string, args?: string[], opts?: ShOptions): Promise<ShResult>;
    /** Runs an allowed program and throws if exitCode is non-zero. */
    must(program: string, args?: string[], opts?: ShOptions): Promise<ShResult>;
  }

  /** Reusable role definition with an optional default brief initializer. */
  export class Role {
    readonly name: string;
    /** Creates a role with a valid path-segment name and an optional brief initializer callback. */
    constructor(name: string, initFn?: (brief: Brief, task: Task) => void);
    /** Creates an {@link Assignment} seating this role in a {@link State}, with optional step instructions. */
    task(instructionOrFn?: string | ((brief: Brief, task: Task) => void)): Assignment;
  }

  /** Seated role assignment created by {@link Role.task} and passed to {@link State}. */
  export interface Assignment {
    readonly role: Role;
    /** Sets an explicit slot name to distinguish multiple assignments of the same role in one state. */
    as(slotName: string): this;
    /** Declares a valid outcome name and its human-readable meaning for this assignment. */
    addOutcome(name: string, meaning: string): this;
    /** Attaches a helper role to this assignment. */
    helper(role: Role, instructionOrFn?: string | ((brief: Brief, task: Task) => void)): this;
  }

  /** State handle returned by {@link State.owner} or {@link State.code}. */
  export interface OwnerOrCodeState {
    /** Declares a valid outcome name and its human-readable meaning for this state. */
    addOutcome(name: string, meaning: string): this;
  }

  /** Workflow state representing one or more parallel agent assignments, an owner gate, or a code step. */
  export class State {
    /** Creates an agent state from one or more {@link Assignment} instances. */
    constructor(...assignments: Assignment[]);
    /** Creates an owner decision gate that pauses until the owner advances it with a declared outcome. */
    static owner(instructionOrFn?: string | ((brief: Brief, task: Task) => void)): OwnerOrCodeState;
    /** Creates a code step run inside task create or task advance that returns a declared outcome or {@link RerouteResult}. */
    static code(asyncFn: (task: Task, sh: Sh) => Promise<string | RerouteResult> | string | RerouteResult): OwnerOrCodeState;
  }

  /** Optional guard or diagram label passed after the condition in {@link StateMachine.addTransition}. */
  export type TransitionGuard = LimitGuard | ((task: Task) => boolean) | string;

  /** Workflow or nested sub-machine composed of states, exits, and ordered transitions. */
  export class StateMachine {
    readonly name: string;
    /** Creates a named state machine. */
    constructor(name: string);
    /** Sets the task worktree path template (supporting {id}) or resolver callback (top-level machine only). */
    setWorktree(templateOrFn: string | ((task: Task) => string)): this;
    /** Registers a preflight tool check run by lgtm check through allowed-programs (top-level machine only). */
    addCheck(name: string, program: string, args?: string[]): this;
    /** Adds a state or nested StateMachine under a unique name. */
    addState(name: string, stateOrMachine: State | OwnerOrCodeState | StateMachine): this;
    /** Declares a terminal exit node for this machine. */
    addExit(name: string): this;
    /** Sets the initial state entered when this machine starts. */
    setStartState(name: string): this;
    /** Adds an ordered transition from a state to a target state or exit, matching an outcome or predicate with optional limit, task guards, and diagram label. Predicate conditions are allowed on agent states only; {@link limit} guards are refused on owner states. Pass an explicit label string in guards for custom diagram labels on multi-statement block-body predicates. */
    addTransition(
      from: string,
      to: string,
      condition: string | ((results: Results) => boolean),
      ...guards: TransitionGuard[]
    ): this;
  }

  /** Creates a {@link LimitGuard} capping how many times a transition edge may fire since the last owner decision. */
  export function limit(n: number): LimitGuard;
  /** Creates a {@link RerouteResult} targeting another discovered workflow from a State.code step; the step must declare {@link REROUTED} via addOutcome. */
  export function reroute(workflowName: string): RerouteResult;

  /** Opt-in git helpers built on sh("git", ...). Requires git 2.31+ for checkWorktree (--path-format=absolute). */
  export const git: {
    /** Returns the full commit SHA of HEAD in dir. */
    head(sh: Sh, dir: string): Promise<string>;
    /** Returns the current branch name in dir, or null when HEAD is detached. */
    branch(sh: Sh, dir: string): Promise<string | null>;
    /** Verifies dir is a worktree root belonging to main and checked out on expectedBranch (requires git 2.31+). */
    checkWorktree(sh: Sh, dir: string, main: string, expectedBranch: string): Promise<void>;
    /** Records HEAD as verified_commit in task data on first call, or throws if HEAD differs from the recorded commit. */
    verifyCommit(sh: Sh, task: Task, dir: string): Promise<string>;
    /** Clears the recorded verified_commit key from task data. */
    clearVerified(task: Task): void;
  };
}
