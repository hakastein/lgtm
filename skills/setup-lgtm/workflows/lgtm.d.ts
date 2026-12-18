declare module "lgtm" {
  export const REROUTED: "rerouted";

  export interface LimitGuard {
    readonly max: number;
  }

  export interface RerouteResult {
    readonly outcome: "rerouted";
    readonly workflow: string;
  }

  export interface BriefRef {
    readonly role: string;
    readonly inGroup: boolean;
    readonly path: string;
    toString(): string;
  }

  export interface Brief {
    read(path: string): this;
    soul(path: string): this;
    say(text: string): this;
    skill(name: string): this;
    attach(pathOrPaths: string | null | undefined | Array<string | null | undefined>): this;
    command(cmd: string): this;
    continue(refOrPath: BriefRef | string): this;
    interactive(): this;
    helper(role: Role, instructionOrFn?: string | ((brief: Brief, task: Task) => void)): this;
    clear(): this;
    clearHelpers(): this;
  }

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

  export interface HistoryEntry {
    readonly step: string;
    readonly round: number;
    readonly outcome: string;
    readonly entered: string;
    readonly left: string;
    readonly edges?: ReadonlyArray<{ readonly from: string; readonly transitionIdx: number; readonly to: string }>;
    readonly reports?: ReadonlyArray<HistoryReport>;
  }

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
    answers(step?: string): string[];
    lastAnswer(step: string): string | null;
    lastBrief(roleOrName: Role | string, opts?: { inGroup?: boolean }): BriefRef;
    get(key: string): string | undefined;
    /** Persists a key-value string on the task (pass null/undefined to delete). Only allowed inside State.code. */
    set(key: string, value: string | null | undefined): void;
  }

  export interface LaunchOutcome {
    readonly slot: string;
    readonly role: string;
    readonly model: string;
    readonly outcome: string;
    readonly answer: string;
    readonly reroute: string;
  }

  export interface SubResults {
    readonly outcomes: ReadonlyArray<LaunchOutcome>;
    all(outcome: string): boolean;
    any(outcome: string): boolean;
    none(outcome: string): boolean;
    count(outcome: string): number;
  }

  export interface Results extends SubResults {
    of(slotOrRole: Role | string): SubResults;
  }

  export interface ShOptions {
    cwd?: string;
    env?: Record<string, string>;
    check?: boolean;
  }

  export interface ShResult {
    readonly stdout: string;
    readonly stderr: string;
    readonly exitCode: number;
  }

  export interface Sh {
    (program: string, args?: string[], opts?: ShOptions): Promise<ShResult>;
    must(program: string, args?: string[], opts?: ShOptions): Promise<ShResult>;
  }

  export class Role {
    readonly name: string;
    constructor(name: string, initFn?: (brief: Brief, task: Task) => void);
    task(instructionOrFn?: string | ((brief: Brief, task: Task) => void)): Assignment;
  }

  export class Assignment {
    readonly role: Role;
    as(slotName: string): this;
    addOutcome(name: string, meaning: string): this;
    helper(role: Role, instructionOrFn?: string | ((brief: Brief, task: Task) => void)): this;
  }

  export interface OwnerOrCodeState {
    addOutcome(name: string, meaning: string): this;
  }

  export class State {
    constructor(...assignments: Assignment[]);
    static owner(instructionOrFn?: string | ((brief: Brief, task: Task) => void)): OwnerOrCodeState;
    static code(asyncFn: (task: Task, sh: Sh) => Promise<string | RerouteResult> | string | RerouteResult): OwnerOrCodeState;
  }

  export type TransitionGuard = LimitGuard | ((task: Task) => boolean) | string;

  export class StateMachine {
    readonly name: string;
    constructor(name: string);
    setWorktree(templateOrFn: string | ((task: Task) => string)): this;
    addCheck(name: string, program: string, args?: string[]): this;
    addState(name: string, stateOrMachine: State | OwnerOrCodeState | StateMachine): this;
    addExit(name: string): this;
    setStartState(name: string): this;
    addTransition(
      from: string,
      to: string,
      condition: string | ((results: Results) => boolean),
      ...guards: TransitionGuard[]
    ): this;
  }

  export function limit(n: number): LimitGuard;
  export function reroute(workflowName: string): RerouteResult;

  /** Opt-in git helpers built on sh("git", ...). Requires git 2.31+ for --path-format=absolute. */
  export const git: {
    head(sh: Sh, dir: string): Promise<string>;
    branch(sh: Sh, dir: string): Promise<string | null>;
    checkWorktree(sh: Sh, dir: string, main: string, expectedBranch: string): Promise<void>;
    verifyCommit(sh: Sh, task: Task, dir: string): Promise<string>;
    clearVerified(task: Task): void;
  };
}
