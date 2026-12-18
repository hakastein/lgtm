"use strict";

const host = require("_lgtm_host");
const git = require("./git");

const REROUTED = "rerouted";
const LIMIT_SYM = Symbol("lgtm.limit");
const REROUTE_SYM = Symbol("lgtm.reroute");
const BRIEF_REF_SYM = Symbol("lgtm.briefRef");
const VALIDATION_ERR_SYM = Symbol("lgtm.validationError");

function fail(msg) {
  throw new Error(msg);
}

function validationFail(msg) {
  const err = new Error(msg);
  err[VALIDATION_ERR_SYM] = true;
  throw err;
}

function limit(n) {
  if (typeof n !== "number" || !Number.isInteger(n) || n < 1) {
    fail(`limit must be a positive integer, got ${n}`);
  }
  return Object.freeze({ [LIMIT_SYM]: true, max: n });
}

function reroute(workflowName) {
  if (typeof workflowName !== "string" || workflowName.trim() === "") {
    fail("reroute requires a non-empty workflow name");
  }
  return Object.freeze({ [REROUTE_SYM]: true, outcome: REROUTED, workflow: workflowName });
}

function isLimit(v) {
  return Boolean(v && typeof v === "object" && v[LIMIT_SYM] === true);
}

function isReroute(v) {
  return Boolean(v && typeof v === "object" && v[REROUTE_SYM] === true);
}

function isBriefRef(v) {
  return Boolean(v && typeof v === "object" && v[BRIEF_REF_SYM] === true);
}

class Role {
  constructor(name, initFn) {
    if (typeof name !== "string") {
      fail("Role name must be a string");
    }
    const nameErr = host.checkRoleOrSlot("role", name);
    if (nameErr) fail(nameErr);
    if (initFn !== undefined && typeof initFn !== "function") {
      fail(`Role "${name}": init must be a function`);
    }
    this.name = name;
    this._initFn = initFn || null;
  }

  task(instructionOrFn) {
    if (
      instructionOrFn !== undefined &&
      typeof instructionOrFn !== "string" &&
      typeof instructionOrFn !== "function"
    ) {
      fail(`Role "${this.name}".task: instruction must be a string or function`);
    }
    return new Assignment(this, instructionOrFn);
  }
}

class Assignment {
  constructor(role, instructionOrFn) {
    this.role = role;
    this._instruction = instructionOrFn;
    this._slot = null;
    this._outcomes = [];
    this._outcomeSet = new Set();
    this._helpers = [];
  }

  as(slotName) {
    if (typeof slotName !== "string") {
      fail("Assignment.as: slot name must be a string");
    }
    const slotErr = host.checkRoleOrSlot("slot", slotName);
    if (slotErr) fail(slotErr);
    this._slot = slotName;
    return this;
  }

  addOutcome(name, meaning) {
    addOutcomeTo(this._outcomes, this._outcomeSet, name, meaning);
    return this;
  }

  helper(role, instructionOrFn) {
    if (!(role instanceof Role)) {
      fail("Assignment.helper: first argument must be a Role");
    }
    if (
      instructionOrFn !== undefined &&
      typeof instructionOrFn !== "string" &&
      typeof instructionOrFn !== "function"
    ) {
      fail("Assignment.helper: instruction must be a string or function");
    }
    this._helpers.push({ role, instruction: instructionOrFn });
    return this;
  }
}

function addOutcomeTo(list, set, name, meaning) {
  if (typeof name !== "string" || name.trim() === "") {
    fail("outcome name must be a non-empty string");
  }
  if (name === "CANNOT") {
    fail('outcome "CANNOT" is reserved');
  }
  if (typeof meaning !== "string" || meaning.trim() === "") {
    fail(`outcome "${name}" requires a non-empty meaning`);
  }
  if (set.has(name)) {
    fail(`duplicate outcome "${name}"`);
  }
  set.add(name);
  list.push({ name, meaning, place: host.place() });
}

class State {
  constructor(...assignments) {
    if (assignments.length === 0) {
      fail("State requires at least one assignment");
    }
    const roleCounts = new Map();
    for (const a of assignments) {
      if (!(a instanceof Assignment)) {
        fail("State arguments must be Role.task(...) assignments");
      }
      if (!a._slot) {
        roleCounts.set(a.role.name, (roleCounts.get(a.role.name) || 0) + 1);
      }
    }
    const roleSeen = new Map();
    const slotSet = new Set();
    this._kind = "agent";
    this._assignments = assignments.map((a) => {
      let slot = a._slot;
      if (!slot) {
        if (roleCounts.get(a.role.name) === 1) {
          slot = a.role.name;
        } else {
          const n = (roleSeen.get(a.role.name) || 0) + 1;
          roleSeen.set(a.role.name, n);
          slot = `${a.role.name}-${n}`;
        }
      }
      if (slotSet.has(slot)) {
        fail(`duplicate slot "${slot}" in state`);
      }
      slotSet.add(slot);
      return {
        slot,
        role: a.role,
        instruction: a._instruction,
        outcomes: a._outcomes,
        outcomeSet: a._outcomeSet,
        helpers: a._helpers,
      };
    });
  }

  static owner(instructionOrFn) {
    if (
      instructionOrFn !== undefined &&
      typeof instructionOrFn !== "string" &&
      typeof instructionOrFn !== "function"
    ) {
      fail("State.owner: instruction must be a string or function");
    }
    const st = Object.create(OwnerOrCodeState.prototype);
    st._kind = "owner";
    st._instruction = instructionOrFn;
    st._outcomes = [];
    st._outcomeSet = new Set();
    return st;
  }

  static code(asyncFn) {
    if (typeof asyncFn !== "function") {
      fail("State.code: argument must be a function");
    }
    const st = Object.create(OwnerOrCodeState.prototype);
    st._kind = "code";
    st._fn = asyncFn;
    st._outcomes = [];
    st._outcomeSet = new Set();
    return st;
  }
}

class OwnerOrCodeState {
  addOutcome(name, meaning) {
    addOutcomeTo(this._outcomes, this._outcomeSet, name, meaning);
    return this;
  }
}

class StateMachine {
  constructor(name) {
    if (typeof name !== "string") {
      fail("StateMachine name must be a string");
    }
    const segErr = host.checkSegment("machine", name);
    if (segErr) fail(segErr);
    this.name = name;
    this._place = host.place();
    this._states = new Map();
    this._stateOrder = [];
    this._exits = new Map();
    this._exitOrder = [];
    this._start = null;
    this._transitions = new Map();
    this._worktree = null;
    this._checks = [];
    this._checkNames = new Set();
  }

  setWorktree(templateOrFn) {
    if (typeof templateOrFn !== "string" && typeof templateOrFn !== "function") {
      fail("setWorktree: argument must be a string template or function");
    }
    if (typeof templateOrFn === "string" && templateOrFn.trim() === "") {
      fail("setWorktree: template must not be empty");
    }
    this._worktree = templateOrFn;
    return this;
  }

  addCheck(name, program, args) {
    if (typeof name !== "string" || name.trim() === "") {
      fail("addCheck: name must be a non-empty string");
    }
    if (this._checkNames.has(name)) {
      fail(`addCheck: duplicate check "${name}"`);
    }
    if (typeof program !== "string" || program.trim() === "") {
      fail(`addCheck "${name}": program must be a non-empty string`);
    }
    let argList = [];
    if (args !== undefined) {
      if (!Array.isArray(args)) {
        fail(`addCheck "${name}": args must be an array of strings`);
      }
      for (const a of args) {
        if (typeof a !== "string") {
          fail(`addCheck "${name}": args entries must be strings`);
        }
        argList.push(a);
      }
    }
    this._checkNames.add(name);
    this._checks.push({ name, program, args: argList });
    return this;
  }

  addState(name, stateOrMachine) {
    if (typeof name !== "string") {
      fail("addState: name must be a string");
    }
    const stepErr = host.checkStep(name);
    if (stepErr) fail(stepErr);
    if (this._states.has(name) || this._exits.has(name)) {
      fail(`state "${name}" is already declared in "${this.name}"`);
    }
    if (stateOrMachine instanceof StateMachine) {
      if (stateOrMachine._worktree !== null) {
        fail(`nested machine "${name}" must not call setWorktree (top-level only)`);
      }
      if (stateOrMachine._checks.length > 0) {
        fail(`nested machine "${name}" must not call addCheck (top-level only)`);
      }
    } else if (!(stateOrMachine instanceof State) && !(stateOrMachine instanceof OwnerOrCodeState)) {
      fail(`addState "${name}": value must be a State or StateMachine`);
    }
    this._states.set(name, { value: stateOrMachine, place: host.place() });
    this._stateOrder.push(name);
    return this;
  }

  addExit(name) {
    if (typeof name !== "string") {
      fail("addExit: name must be a string");
    }
    const exitErr = host.checkSegment("exit", name);
    if (exitErr) fail(exitErr);
    if (this._states.has(name) || this._exits.has(name)) {
      fail(`exit "${name}" is already declared in "${this.name}"`);
    }
    this._exits.set(name, { name, place: host.place() });
    this._exitOrder.push(name);
    return this;
  }

  setStartState(name) {
    if (typeof name !== "string" || !this._states.has(name)) {
      fail(`setStartState: "${name}" is not a declared state in "${this.name}"`);
    }
    this._start = name;
    return this;
  }

  addTransition(from, to, condition, ...guards) {
    if (typeof from !== "string" || !this._states.has(from)) {
      fail(`addTransition: source state "${from}" is not declared in "${this.name}"`);
    }
    if (typeof to !== "string" || (!this._states.has(to) && !this._exits.has(to))) {
      fail(`addTransition: target "${to}" is not declared in "${this.name}"`);
    }
    const src = this._states.get(from).value;
    const isAgent = src instanceof State && src._kind === "agent";
    const isOwner = src instanceof OwnerOrCodeState && src._kind === "owner";

    let outcome = "";
    let conditionFn = null;
    if (typeof condition === "string") {
      if (condition.trim() === "") {
        fail(`addTransition from "${from}": outcome must not be empty`);
      }
      outcome = condition;
    } else if (typeof condition === "function") {
      if (!isAgent) {
        fail(`addTransition from "${from}": predicate conditions are only supported on agent states`);
      }
      conditionFn = condition;
    } else {
      fail(`addTransition from "${from}": condition must be an outcome string or function`);
    }

    let limitMax = 0;
    const taskGuards = [];
    let label = "";
    for (const g of guards) {
      if (isLimit(g)) {
        if (isOwner) {
          fail(`addTransition from owner state "${from}": limit() is not allowed on owner states`);
        }
        if (limitMax > 0) {
          fail(`addTransition from "${from}": at most one limit() per transition`);
        }
        limitMax = g.max;
      } else if (typeof g === "function") {
        taskGuards.push(g);
      } else if (typeof g === "string") {
        label = g;
      } else {
        fail(`addTransition from "${from}": invalid guard argument`);
      }
    }

    const list = this._transitions.get(from) || [];
    list.push({
      from,
      to,
      outcome,
      conditionFn,
      taskGuards,
      limitMax,
      label,
      place: host.place(),
    });
    this._transitions.set(from, list);
    return this;
  }
}

class BriefBuilder {
  constructor(kind, slot, role) {
    this._kind = kind;
    this._slot = slot || "";
    this._role = role || "";
    this._soul = "";
    this._command = "";
    this._keep = false;
    this._continueRole = "";
    this._continueInGroup = false;
    this._continuesPath = "";
    this._interactive = false;
    this._dynamicSkipped = false;
    this._dynamicError = "";
    this._items = [];
    this._helpers = [];
  }

  read(path) {
    if (typeof path !== "string" || path.trim() === "") {
      fail("brief.read: path must be a non-empty string");
    }
    this._items.push({ kind: "read", value: path });
    return this;
  }

  soul(path) {
    if (typeof path !== "string" || path.trim() === "") {
      fail("brief.soul: path must be a non-empty string");
    }
    this._soul = path;
    return this;
  }

  say(text) {
    if (text === null || text === undefined) return this;
    const s = String(text);
    if (s !== "") {
      this._items.push({ kind: "say", value: s });
    }
    return this;
  }

  skill(name) {
    if (typeof name !== "string" || name.trim() === "") {
      fail("brief.skill: name must be a non-empty string");
    }
    this._items.push({ kind: "skill", value: name });
    return this;
  }

  attach(pathOrPaths) {
    const add = (v) => {
      if (v === null || v === undefined || v === "") return;
      if (Array.isArray(v)) {
        for (const item of v) add(item);
        return;
      }
      const s = String(v);
      if (s !== "") {
        this._items.push({ kind: "attach", value: s });
      }
    };
    add(pathOrPaths);
    return this;
  }

  command(cmd) {
    if (typeof cmd !== "string" || cmd.trim() === "") {
      fail("brief.command: command must be a non-empty string");
    }
    this._command = cmd;
    return this;
  }

  continue(refOrPath) {
    if (isBriefRef(refOrPath)) {
      this._keep = true;
      this._continueRole = refOrPath.role;
      this._continueInGroup = Boolean(refOrPath.inGroup);
      this._continuesPath = "";
      return this;
    }
    if (typeof refOrPath === "string" && refOrPath.trim() !== "") {
      this._keep = true;
      this._continueRole = "";
      this._continueInGroup = false;
      this._continuesPath = refOrPath;
      return this;
    }
    fail("brief.continue: argument must be a BriefRef from task.lastBrief(...) or a non-empty path string");
  }

  interactive() {
    this._interactive = true;
    return this;
  }

  helper(role, instructionOrFn) {
    if (!(role instanceof Role)) {
      fail("brief.helper: first argument must be a Role");
    }
    if (
      instructionOrFn !== undefined &&
      typeof instructionOrFn !== "string" &&
      typeof instructionOrFn !== "function"
    ) {
      fail("brief.helper: instruction must be a string or function");
    }
    this._helpers.push({ role, instruction: instructionOrFn });
    return this;
  }

  clear() {
    this._soul = "";
    this._command = "";
    this._keep = false;
    this._continueRole = "";
    this._continueInGroup = false;
    this._continuesPath = "";
    this._interactive = false;
    this._dynamicSkipped = false;
    this._dynamicError = "";
    this._items = [];
    return this;
  }

  clearHelpers() {
    this._helpers = [];
    return this;
  }

  toJSON(resolvedHelpers) {
    return {
      kind: this._kind,
      slot: this._slot,
      role: this._role,
      soul: this._soul,
      command: this._command,
      keep: this._keep,
      continueRole: this._continueRole,
      continueInGroup: this._continueInGroup,
      continuesPath: this._continuesPath,
      interactive: this._interactive,
      dynamicSkipped: this._dynamicSkipped,
      dynamicError: this._dynamicError,
      items: this._items,
      helpers: resolvedHelpers || [],
    };
  }
}

function makeTaskProxy(tc, mutableData) {
  const answersMap = tc.answers || {};
  const allAnswers = [];
  if (Array.isArray(tc.allAnswers)) {
    for (const a of tc.allAnswers) allAnswers.push(a);
  } else {
    for (const k of Object.keys(answersMap)) {
      for (const a of answersMap[k] || []) allAnswers.push(a);
    }
  }
  const dataStore = Object.assign({}, tc.data || {});
  const frozenHistory = Object.freeze((tc.history || []).map((h) => Object.freeze(h)));

  const taskObj = {
    id: tc.id || "",
    workflow: tc.workflow || "",
    reason: tc.reason || "",
    step: tc.step || "",
    round: tc.round || 0,
    repo: tc.repo || "",
    runDir: tc.runDir || "",
    worktree: tc.worktree || "",
    taskFile: tc.taskFile || "",
    history: frozenHistory,
    get data() {
      return Object.freeze(Object.assign({}, dataStore));
    },
    answers(step) {
      if (step === undefined || step === null || step === "") {
        return allAnswers.slice();
      }
      const list = answersMap[String(step)];
      return list ? list.slice() : [];
    },
    lastAnswer(step) {
      const list = taskObj.answers(step);
      return list.length > 0 ? list[list.length - 1] : null;
    },
    lastBrief(roleOrName, opts) {
      let roleName = "";
      if (roleOrName instanceof Role) {
        roleName = roleOrName.name;
      } else if (typeof roleOrName === "string") {
        roleName = roleOrName;
      } else {
        fail("task.lastBrief: first argument must be a Role or role name string");
      }
      const inGroup = Boolean(opts && opts.inGroup);
      const path = host.lastBrief ? host.lastBrief(roleName, inGroup) : "";
      return Object.freeze({
        [BRIEF_REF_SYM]: true,
        role: roleName,
        inGroup,
        path: path || "",
        toString() {
          return path || "";
        },
      });
    },
    get(key) {
      const k = String(key);
      return Object.prototype.hasOwnProperty.call(dataStore, k) ? dataStore[k] : undefined;
    },
    set(key, value) {
      if (!mutableData) {
        fail("task.set is only allowed inside a code step");
      }
      const k = String(key);
      if (value === null || value === undefined) {
        delete dataStore[k];
      } else {
        dataStore[k] = String(value);
      }
    },
  };
  return { task: Object.freeze(taskObj), dataStore };
}

function wrapOutcomesArray(arr, onCount) {
  if (!onCount) return arr;
  return new Proxy(arr, {
    get(target, prop, receiver) {
      if (prop === "length") {
        onCount();
      }
      return Reflect.get(target, prop, receiver);
    },
  });
}

function makeResultsView(entries, allowedOutcomes, assignments, onCount) {
  const checkOutcome = (o) => {
    if (typeof o !== "string" || !allowedOutcomes.has(o)) {
      validationFail(`outcome "${o}" is not declared on this step`);
    }
  };
  const frozenEntries = Object.freeze(entries.map((e) => Object.freeze(Object.assign({}, e))));
  const view = {
    outcomes: wrapOutcomesArray(frozenEntries, onCount),
    all(o) {
      checkOutcome(o);
      return entries.length > 0 && entries.every((e) => e.outcome === o);
    },
    any(o) {
      checkOutcome(o);
      return entries.some((e) => e.outcome === o);
    },
    none(o) {
      checkOutcome(o);
      return entries.every((e) => e.outcome !== o);
    },
    count(o) {
      checkOutcome(o);
      if (onCount) onCount();
      let n = 0;
      for (const e of entries) {
        if (e.outcome === o) n++;
      }
      return n;
    },
  };
  if (assignments) {
    view.of = (slotOrRole) => {
      const name = slotOrRole instanceof Role ? slotOrRole.name : String(slotOrRole);
      let matched = assignments.filter((a) => a.slot === name);
      if (matched.length === 0) {
        matched = assignments.filter((a) => a.role.name === name);
      }
      if (matched.length === 0) {
        validationFail(`unknown slot or role "${name}" in results.of(...)`);
      }
      const subSlots = new Set(matched.map((a) => a.slot));
      const subAllowed = new Set();
      for (const a of matched) {
        for (const o of a.outcomeSet) subAllowed.add(o);
      }
      const subEntries = entries.filter((e) => subSlots.has(e.slot));
      return makeResultsView(subEntries, subAllowed, null, onCount);
    };
  }
  return Object.freeze(view);
}

function flattenAndValidate(rootSM) {
  const states = {};
  const order = [];
  const transitions = {};
  const stateValues = new Map();
  const exitTargets = new Set();

  function exitKey(parent, exitName) {
    return parent ? `${parent}/${exitName}` : exitName;
  }

  function visitMachine(sm, parentName) {
    if (!sm._start) {
      fail(`${sm._place ? sm._place + ": " : ""}machine "${sm.name}" has no start state`);
    }
    if (sm._exitOrder.length === 0) {
      fail(`${sm._place ? sm._place + ": " : ""}machine "${sm.name}" has no exit`);
    }

    for (const name of sm._stateOrder) {
      const entry = sm._states.get(name);
      if (states[name]) {
        fail(`${entry.place ? entry.place + ": " : ""}duplicate state name "${name}" across machines`);
      }
      const val = entry.value;
      order.push(name);
      if (val instanceof StateMachine) {
        states[name] = {
          name,
          parent: parentName,
          kind: "machine",
          initial: val._start,
          place: entry.place,
        };
        stateValues.set(name, { kind: "machine", sm: val, place: entry.place });
        visitMachine(val, name);
      } else if (val instanceof State) {
        if (val._assignments.length === 0) {
          fail(`state "${name}" has no assignments`);
        }
        const assignSpecs = val._assignments.map((a) => {
          if (a.outcomes.length === 0) {
            fail(`${entry.place ? entry.place + ": " : ""}assignment "${a.slot}" at state "${name}" declares no outcomes`);
          }
          return {
            slot: a.slot,
            role: a.role.name,
            outcomes: a.outcomes.map((o) => ({ name: o.name, meaning: o.meaning, place: o.place })),
          };
        });
        states[name] = {
          name,
          parent: parentName,
          kind: "agent",
          assignments: assignSpecs,
          place: entry.place,
        };
        stateValues.set(name, { kind: "agent", state: val, place: entry.place });
      } else {
        if (val._outcomes.length === 0) {
          fail(`${entry.place ? entry.place + ": " : ""}state "${name}" declares no outcomes`);
        }
        states[name] = {
          name,
          parent: parentName,
          kind: val._kind,
          outcomes: val._outcomes.map((o) => ({ name: o.name, meaning: o.meaning, place: o.place })),
          place: entry.place,
        };
        stateValues.set(name, { kind: val._kind, state: val, place: entry.place });
      }
    }

    for (const exName of sm._exitOrder) {
      const ex = sm._exits.get(exName);
      const key = exitKey(parentName, exName);
      if (states[key]) {
        fail(`${ex.place ? ex.place + ": " : ""}duplicate state/exit name "${key}"`);
      }
      order.push(key);
      states[key] = {
        name: key,
        parent: parentName,
        kind: "exit",
        place: ex.place,
      };
      exitTargets.add(key);
    }

    for (const from of sm._stateOrder) {
      const rawList = sm._transitions.get(from) || [];
      const srcInfo = stateValues.get(from);
      const list = rawList.map((t, idx) => {
        const toKey = sm._exits.has(t.to) ? exitKey(parentName, t.to) : t.to;
        return {
          from,
          idx,
          to: toKey,
          outcome: t.outcome,
          label: t.label,
          limitMax: t.limitMax,
          hasPredicate: Boolean(t.conditionFn || t.taskGuards.length > 0),
          place: t.place,
          _raw: t,
        };
      });
      transitions[from] = list;

      if (srcInfo.kind === "machine") {
        const childSM = srcInfo.sm;
        const handledExits = new Set();
        for (const t of list) {
          if (!childSM._exits.has(t.outcome)) {
            fail(`${t.place ? t.place + ": " : ""}transition from "${from}" on "${t.outcome}" does not match any exit of "${from}"`);
          }
          handledExits.add(t.outcome);
        }
        for (const exName of childSM._exitOrder) {
          if (!handledExits.has(exName)) {
            const ex = childSM._exits.get(exName);
            fail(`${ex.place ? ex.place + ": " : ""}exit "${exName}" of machine "${from}" has no outgoing transition`);
          }
        }
      } else if (srcInfo.kind === "owner" || srcInfo.kind === "code") {
        if (list.length === 0) {
          fail(`${srcInfo.place ? srcInfo.place + ": " : ""}state "${from}" has no outgoing transitions`);
        }
        const declared = srcInfo.state._outcomeSet;
        const covered = new Set();
        for (const t of list) {
          if (!declared.has(t.outcome)) {
            fail(`${t.place ? t.place + ": " : ""}transition from "${from}" names undeclared outcome "${t.outcome}"`);
          }
          covered.add(t.outcome);
          if (t.outcome === REROUTED) {
            const toState = states[t.to];
            const toBase = toState && toState.parent ? t.to.slice(toState.parent.length + 1) : t.to;
            if (!toState || toState.kind !== "exit" || toBase !== REROUTED) {
              fail(`${t.place ? t.place + ": " : ""}rerouted transition from "${from}" must target a "rerouted" exit`);
            }
          }
          const toState = states[t.to];
          const toBase = toState && toState.parent ? t.to.slice(toState.parent.length + 1) : t.to;
          if (toState && toState.kind === "exit" && toBase === REROUTED && t.outcome !== REROUTED) {
            fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" must carry outcome "rerouted"`);
          }
        }
        for (const o of srcInfo.state._outcomes) {
          if (!covered.has(o.name)) {
            fail(`${o.place ? o.place + ": " : ""}declared outcome "${o.name}" at state "${from}" has no transition`);
          }
        }
      } else if (srcInfo.kind === "agent") {
        if (list.length === 0) {
          fail(`${srcInfo.place ? srcInfo.place + ": " : ""}state "${from}" has no outgoing transitions`);
        }
        validateAgentStepTransitions(from, srcInfo.state._assignments, list, states);
      }
    }
  }

  visitMachine(rootSM, "");

  // Resolve leaf start state.
  let startLeaf = rootSM._start;
  while (states[startLeaf] && states[startLeaf].kind === "machine") {
    startLeaf = states[startLeaf].initial;
  }

  // Strip internal _raw from transitions for serialization.
  const cleanTransitions = {};
  for (const from of Object.keys(transitions)) {
    cleanTransitions[from] = transitions[from].map((t) => ({
      from: t.from,
      idx: t.idx,
      to: t.to,
      outcome: t.outcome,
      label: t.label,
      limitMax: t.limitMax,
      hasPredicate: t.hasPredicate,
      place: t.place,
    }));
  }

  return {
    graph: {
      name: rootSM.name,
      startState: startLeaf,
      topInitial: rootSM._start,
      order,
      states,
      transitions: cleanTransitions,
      checks: rootSM._checks,
      hasWorktree: rootSM._worktree !== null,
    },
    stateValues,
    transitions,
  };
}

function buildProbeVectors(assignments) {
  let product = 1;
  for (const a of assignments) {
    product *= a.outcomes.length;
    if (product > 256) break;
  }
  if (product <= 256) {
    let vectors = [[]];
    for (const a of assignments) {
      const next = [];
      for (const v of vectors) {
        for (const o of a.outcomes) {
          next.push(v.concat([o.name]));
        }
      }
      vectors = next;
    }
    return { exact: true, vectors };
  }

  // Representative vectors strictly from each assignment's own declared set D_i.
  const vectors = [];
  const seen = new Set();
  const push = (vec) => {
    const key = vec.join("\x00");
    if (!seen.has(key)) {
      seen.add(key);
      vectors.push(vec);
    }
  };
  const defaults = assignments.map((a) => a.outcomes[0].name);
  push(defaults);
  for (let i = 0; i < assignments.length; i++) {
    for (const o of assignments[i].outcomes) {
      // Single-assignment deviating vector.
      const v1 = defaults.slice();
      v1[i] = o.name;
      push(v1);
      // Homogeneous where possible.
      const v2 = assignments.map((a) => (a.outcomeSet.has(o.name) ? o.name : a.outcomes[0].name));
      push(v2);
    }
  }
  return { exact: false, vectors };
}

function makeShortCircuitProbe(boolVal, allowedOutcomes, assignments, allowOf, recordCall, prefix, onCount) {
  const checkOutcome = (o) => {
    if (typeof o !== "string" || !allowedOutcomes.has(o)) {
      validationFail(`outcome "${o}" is not declared on this step`);
    }
  };
  const note = (method, o) => {
    if (recordCall) {
      recordCall(`${prefix || ""}${method}(${o})`);
    }
  };
  const dummyEntries = Object.freeze(
    (assignments || []).map((a) =>
      Object.freeze({
        slot: a.slot,
        role: a.role.name,
        model: "",
        outcome: a.outcomes[0].name,
        answer: "",
        reroute: a.outcomes[0].name === REROUTED ? "target" : "",
      })
    )
  );
  const view = {
    outcomes: wrapOutcomesArray(dummyEntries, onCount),
    all(o) {
      checkOutcome(o);
      note("all", o);
      return boolVal;
    },
    any(o) {
      checkOutcome(o);
      note("any", o);
      return boolVal;
    },
    none(o) {
      checkOutcome(o);
      note("none", o);
      return boolVal;
    },
    count(o) {
      checkOutcome(o);
      note("count", o);
      if (onCount) onCount();
      return boolVal ? 1 : 0;
    },
  };
  if (allowOf) {
    view.of = (slotOrRole) => {
      const name = slotOrRole instanceof Role ? slotOrRole.name : String(slotOrRole);
      let matched = assignments.filter((a) => a.slot === name);
      if (matched.length === 0) {
        matched = assignments.filter((a) => a.role.name === name);
      }
      if (matched.length === 0) {
        validationFail(`unknown slot or role "${name}" in results.of(...)`);
      }
      const subAllowed = new Set();
      for (const a of matched) {
        for (const o of a.outcomeSet) subAllowed.add(o);
      }
      return makeShortCircuitProbe(boolVal, subAllowed, matched, false, recordCall, `of(${name}).`, onCount);
    };
  }
  return Object.freeze(view);
}

function derivePredicateLabel(fn, recordedTerms) {
  const src = String(fn || "").trim();
  let param = "";
  let body = "";

  const arrowMatch = src.match(/^\(?([A-Za-z_$][\w$]*)\)?\s*=>\s*([\s\S]+)$/);
  if (arrowMatch) {
    param = arrowMatch[1];
    body = arrowMatch[2].trim();
  } else {
    const fnMatch = src.match(/^function(?:\s+[A-Za-z_$][\w$]*)?\s*\(\s*([A-Za-z_$][\w$]*)\s*\)\s*([\s\S]+)$/);
    if (fnMatch) {
      param = fnMatch[1];
      body = fnMatch[2].trim();
    }
  }

  if (body.startsWith("{") && body.endsWith("}")) {
    const inner = body.slice(1, -1).trim();
    const retMatch = inner.match(/^return\s+([\s\S]+?);?$/);
    if (retMatch && !retMatch[1].includes(";")) {
      body = retMatch[1].trim();
    } else {
      body = "";
    }
  }

  if (body && param) {
    let expr = body.replace(/\s+/g, " ");
    const paramRe = new RegExp(`\\b${param}\\.`, "g");
    expr = expr.replace(paramRe, "");
    expr = expr.replace(/\b(all|any|none|count|of)\(\s*["'`]([^"'`]+)["'`]\s*\)/g, "$1($2)");
    expr = expr.replace(/"/g, "'");
    if (expr.length > 0 && expr.length <= 120) {
      return expr;
    }
  }
  if (recordedTerms.length > 0) {
    return recordedTerms.join(", ");
  }
  return "";
}

function buildProbeEntrySets(assignments, vectors) {
  const sets = [];
  // Multiplicity 1: one launch per assignment (used for coverage as well as satisfiability).
  for (const vec of vectors) {
    sets.push({
      coverable: true,
      entries: assignments.map((a, i) => ({
        assignIdx: i,
        slot: a.slot,
        role: a.role.name,
        model: "",
        outcome: vec[i],
        answer: "",
        reroute: vec[i] === REROUTED ? "target" : "",
      })),
    });
  }
  // Homogeneous multiplicity 2: two launches per assignment sharing vec[i].
  for (const vec of vectors) {
    const entries = [];
    for (let i = 0; i < assignments.length; i++) {
      const a = assignments[i];
      const rr = vec[i] === REROUTED ? "target" : "";
      entries.push({ assignIdx: i, slot: a.slot, role: a.role.name, model: "m1", outcome: vec[i], answer: "", reroute: rr });
      entries.push({ assignIdx: i, slot: a.slot, role: a.role.name, model: "m2", outcome: vec[i], answer: "", reroute: rr });
    }
    sets.push({ coverable: false, entries });
  }
  // Mixed multiplicity 2: one assignment carries a distinct-outcome pair while other slots vary across vectors (up to 256 sets).
  const MAX_MIXED_PAIRS = 256;
  let pairCount = 0;
  let mixedTruncated = false;
  for (let i = 0; i < assignments.length && !mixedTruncated; i++) {
    const a = assignments[i];
    for (let p = 0; p < a.outcomes.length && !mixedTruncated; p++) {
      for (let q = p + 1; q < a.outcomes.length && !mixedTruncated; q++) {
        const o1 = a.outcomes[p].name;
        const o2 = a.outcomes[q].name;
        const seenOther = new Set();
        for (const vec of vectors) {
          const otherKey = vec.map((v, idx) => (idx === i ? "" : v)).join("\x00");
          if (seenOther.has(otherKey)) continue;
          seenOther.add(otherKey);
          if (pairCount >= MAX_MIXED_PAIRS) {
            mixedTruncated = true;
            break;
          }
          pairCount++;
          const entries = [];
          for (let j = 0; j < assignments.length; j++) {
            const aj = assignments[j];
            if (j === i) {
              entries.push({ assignIdx: j, slot: aj.slot, role: aj.role.name, model: "m1", outcome: o1, answer: "", reroute: o1 === REROUTED ? "target" : "" });
              entries.push({ assignIdx: j, slot: aj.slot, role: aj.role.name, model: "m2", outcome: o2, answer: "", reroute: o2 === REROUTED ? "target" : "" });
            } else {
              const oj = vec[j];
              entries.push({ assignIdx: j, slot: aj.slot, role: aj.role.name, model: "", outcome: oj, answer: "", reroute: oj === REROUTED ? "target" : "" });
            }
          }
          sets.push({ coverable: false, entries });
        }
      }
    }
  }
  return { sets, mixedTruncated };
}

function validateAgentStepTransitions(from, assignments, list, states) {
  const unionDeclared = new Set();
  for (const a of assignments) {
    for (const o of a.outcomeSet) unionDeclared.add(o);
  }
  const { exact, vectors } = buildProbeVectors(assignments);
  const { sets: entrySets, mixedTruncated } = buildProbeEntrySets(assignments, vectors);
  const covered = assignments.map(() => new Set());

  for (const t of list) {
    const raw = t._raw;
    const toState = states[t.to];
    const toBase = toState && toState.parent ? t.to.slice(toState.parent.length + 1) : t.to;
    const toRerouted = Boolean(toState && toState.kind === "exit" && toBase === REROUTED);

    if (!raw.conditionFn) {
      // A static outcome string on an agent step matches results.all(outcome),
      // so every assignment's declared outcome set D_i must contain it.
      for (const a of assignments) {
        if (!a.outcomeSet.has(t.outcome)) {
          fail(
            `${t.place ? t.place + ": " : ""}transition from "${from}" on "${t.outcome}" is not declared by assignment "${a.slot}"`
          );
        }
      }
      if (t.outcome === REROUTED && !toRerouted) {
        fail(`${t.place ? t.place + ": " : ""}rerouted transition from "${from}" must target a "rerouted" exit`);
      }
      if (toRerouted && t.outcome !== REROUTED) {
        fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" must carry outcome "rerouted"`);
      }
      for (let i = 0; i < assignments.length; i++) {
        covered[i].add(t.outcome);
      }
      continue;
    }

    // Check both sides of || and && for undeclared outcomes or unknown slots/roles,
    // and record called predicate terms as a label fallback.
    const recordedTerms = [];
    const seenTerms = new Set();
    const recordCall = (term) => {
      if (!seenTerms.has(term)) {
        seenTerms.add(term);
        recordedTerms.push(term);
      }
    };
    let usedCount = false;
    const markCount = () => {
      usedCount = true;
    };
    for (const boolVal of [false, true]) {
      try {
        raw.conditionFn(makeShortCircuitProbe(boolVal, unionDeclared, assignments, true, recordCall, "", markCount));
      } catch (err) {
        if (err && err[VALIDATION_ERR_SYM]) {
          fail(`${t.place ? t.place + ": " : ""}${err.message}`);
        }
      }
    }

    // Pure outcome predicate probing over valid vectors from each D_i at multiplicities 1 and 2.
    let everTrue = false;
    let trueWithoutRerouted = false;
    for (const { entries, coverable } of entrySets) {
      const resView = makeResultsView(entries, unionDeclared, assignments, markCount);
      let matched = false;
      try {
        matched = Boolean(raw.conditionFn(resView));
      } catch (err) {
        fail(`${t.place ? t.place + ": " : ""}${err && err.message ? err.message : String(err)}`);
      }
      if (matched) {
        everTrue = true;
        if (!entries.some((e) => e.outcome === REROUTED)) {
          trueWithoutRerouted = true;
        }
        if (coverable) {
          for (const e of entries) {
            covered[e.assignIdx].add(e.outcome);
          }
        }
      }
    }
    if (exact && !mixedTruncated && !usedCount && !everTrue) {
      fail(`${t.place ? t.place + ": " : ""}transition condition from "${from}" is unsatisfiable for all declared outcomes`);
    }
    if (toRerouted && trueWithoutRerouted) {
      fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" can fire without a "rerouted" outcome`);
    }
    if (!toRerouted && everTrue && !trueWithoutRerouted) {
      fail(`${t.place ? t.place + ": " : ""}rerouted transition from "${from}" must target a "rerouted" exit`);
    }
    if (!t.label) {
      const derived = derivePredicateLabel(raw.conditionFn, recordedTerms);
      if (derived) {
        t.label = derived;
      }
    }
  }

  for (let i = 0; i < assignments.length; i++) {
    const a = assignments[i];
    for (const o of a.outcomes) {
      if (!covered[i].has(o.name)) {
        fail(
          `${o.place ? o.place + ": " : ""}declared outcome "${o.name}" on "${a.slot}" at state "${from}" has no matching transition`
        );
      }
    }
  }
}

function runInstruction(fnOrStr, b, task) {
  if (typeof fnOrStr === "string") {
    b.say(fnOrStr);
  } else if (typeof fnOrStr === "function") {
    fnOrStr(b, task);
  }
}

function buildStepBriefs(stateInfo, task, probeMode) {
  const errMsg = (e) => (e && e.message ? e.message : String(e));
  if (stateInfo.kind === "owner") {
    const b = new BriefBuilder("owner", "", "");
    if (probeMode) {
      try {
        runInstruction(stateInfo.state._instruction, b, task);
      } catch (e) {
        b._dynamicSkipped = true;
        b._dynamicError = errMsg(e);
      }
    } else {
      runInstruction(stateInfo.state._instruction, b, task);
    }
    return { briefs: [b.toJSON([])], dynamicSkipped: b._dynamicSkipped };
  }

  if (stateInfo.kind !== "agent") {
    return { briefs: [], dynamicSkipped: false };
  }

  const assignments = stateInfo.state._assignments;
  const usedSlots = new Set(assignments.map((a) => a.slot));
  const builders = [];
  let anyDynamicSkipped = false;

  for (const a of assignments) {
    const b = new BriefBuilder("assignment", a.slot, a.role.name);
    if (a.role._initFn) {
      if (probeMode) {
        try {
          a.role._initFn(b, task);
        } catch (e) {
          b._dynamicSkipped = true;
          b._dynamicError = b._dynamicError || errMsg(e);
          anyDynamicSkipped = true;
        }
      } else {
        a.role._initFn(b, task);
      }
    }
    for (const h of a.helpers) {
      b.helper(h.role, h.instruction);
    }
    if (probeMode) {
      try {
        runInstruction(a.instruction, b, task);
      } catch (e) {
        b._dynamicSkipped = true;
        b._dynamicError = b._dynamicError || errMsg(e);
        anyDynamicSkipped = true;
      }
    } else {
      runInstruction(a.instruction, b, task);
    }
    builders.push({ assignment: a, builder: b });
  }

  // Count helper role occurrences across the whole step for collision-free default slot naming.
  const helperRoleCounts = new Map();
  for (const { builder } of builders) {
    for (const h of builder._helpers) {
      helperRoleCounts.set(h.role.name, (helperRoleCounts.get(h.role.name) || 0) + 1);
    }
  }

  const out = [];
  const stepSlots = new Set(usedSlots);
  for (const { assignment, builder } of builders) {
    const helperJSONs = [];
    for (const h of builder._helpers) {
      let hSlot = h.role.name;
      if (usedSlots.has(hSlot) || helperRoleCounts.get(h.role.name) > 1 || stepSlots.has(hSlot)) {
        hSlot = `${assignment.slot}-${h.role.name}`;
      }
      const hSlotErr = host.checkRoleOrSlot("helper slot", hSlot);
      if (hSlotErr) fail(hSlotErr);
      if (stepSlots.has(hSlot)) {
        fail(`duplicate helper slot "${hSlot}" at step`);
      }
      stepSlots.add(hSlot);

      const hb = new BriefBuilder("helper", hSlot, h.role.name);
      if (h.role._initFn) {
        if (probeMode) {
          try {
            h.role._initFn(hb, task);
          } catch (e) {
            hb._dynamicSkipped = true;
            hb._dynamicError = hb._dynamicError || errMsg(e);
            anyDynamicSkipped = true;
          }
        } else {
          h.role._initFn(hb, task);
        }
      }
      if (probeMode) {
        try {
          runInstruction(h.instruction, hb, task);
        } catch (e) {
          hb._dynamicSkipped = true;
          hb._dynamicError = hb._dynamicError || errMsg(e);
          anyDynamicSkipped = true;
        }
      } else {
        runInstruction(h.instruction, hb, task);
      }
      helperJSONs.push(hb.toJSON([]));
    }
    out.push(builder.toJSON(helperJSONs));
  }

  return { briefs: out, dynamicSkipped: anyDynamicSkipped };
}

function loadWorkflow(mod) {
  const hasDesc = Object.prototype.hasOwnProperty.call(mod, "description") && mod.description !== undefined;
  const hasWf = Object.prototype.hasOwnProperty.call(mod, "workflow") && mod.workflow !== undefined;
  if (!hasDesc && !hasWf) {
    return { library: true };
  }
  if (!hasDesc || typeof mod.description !== "string" || mod.description.trim() === "") {
    fail("workflow module must export a non-empty string description");
  }
  if (!hasWf || typeof mod.workflow !== "function") {
    fail("workflow module must export a workflow() function");
  }
  const sm = mod.workflow();
  if (!(sm instanceof StateMachine)) {
    fail("exports.workflow() must return a StateMachine");
  }
  return { library: false, description: mod.description, sm };
}

async function __dispatch(mod, op, argJSON) {
  const arg = argJSON ? JSON.parse(argJSON) : {};

  if (op === "inspect") {
    const loaded = loadWorkflow(mod);
    if (loaded.library) {
      return JSON.stringify({ library: true });
    }
    // Validate that the machine builds cleanly.
    flattenAndValidate(loaded.sm);
    return JSON.stringify({ library: false, description: loaded.description });
  }

  const loaded = loadWorkflow(mod);
  if (loaded.library) {
    fail("module exports neither description nor workflow");
  }
  const { description, sm } = loaded;
  const built = flattenAndValidate(sm);

  if (op === "build") {
    return JSON.stringify({ description, graph: built.graph });
  }

  if (op === "worktree") {
    if (sm._worktree === null) {
      return JSON.stringify({ worktree: "" });
    }
    const { task } = makeTaskProxy(arg.task || {}, false);
    let wt;
    if (typeof sm._worktree === "function") {
      wt = sm._worktree(task);
    } else {
      wt = sm._worktree.replace(/\{id\}/g, task.id);
    }
    if (typeof wt !== "string") {
      fail("setWorktree must return a string");
    }
    return JSON.stringify({ worktree: wt });
  }

  if (op === "enter" || op === "probeEnter") {
    const info = built.stateValues.get(arg.step);
    if (!info) {
      fail(`unknown step "${arg.step}"`);
    }
    const { task } = makeTaskProxy(arg.task || {}, false);
    const res = buildStepBriefs(info, task, op === "probeEnter");
    return JSON.stringify(res);
  }

  if (op === "evaluate") {
    const { task } = makeTaskProxy(arg.task || {}, false);
    const outcomes = arg.outcomes || [];
    const taken = arg.taken || {};
    const edges = [];

    let cur = arg.step;
    let curExit = null;
    let firingOutcome = "";
    let rerouteTarget = "";
    for (const o of outcomes) {
      if (o.reroute) rerouteTarget = o.reroute;
    }

    for (let depth = 0; depth < 64; depth++) {
      const info = built.stateValues.get(cur);
      if (!info) {
        fail(`unknown state "${cur}"`);
      }
      const list = built.transitions[cur] || [];
      let chosen = null;

      if (curExit !== null) {
        // Evaluating parent machine's transitions for a nested exit.
        for (const t of list) {
          if (t.outcome !== curExit) continue;
          if (t.limitMax > 0 && (taken[`${cur}\x00${t.idx}`] || 0) >= t.limitMax) continue;
          let guardsOk = true;
          for (const g of t._raw.taskGuards) {
            if (!g(task)) {
              guardsOk = false;
              break;
            }
          }
          if (!guardsOk) continue;
          chosen = t;
          break;
        }
      } else if (info.kind === "agent") {
        const unionDeclared = new Set();
        for (const a of info.state._assignments) {
          for (const o of a.outcomeSet) unionDeclared.add(o);
        }
        const resView = makeResultsView(outcomes, unionDeclared, info.state._assignments);
        for (const t of list) {
          if (t.limitMax > 0 && (taken[`${cur}\x00${t.idx}`] || 0) >= t.limitMax) continue;
          let condOk = false;
          if (t._raw.conditionFn) {
            condOk = Boolean(t._raw.conditionFn(resView));
          } else {
            condOk = resView.all(t.outcome);
          }
          if (!condOk) continue;
          let guardsOk = true;
          for (const g of t._raw.taskGuards) {
            if (!g(task)) {
              guardsOk = false;
              break;
            }
          }
          if (!guardsOk) continue;
          chosen = t;
          break;
        }
      } else {
        // owner or code step
        const ev = outcomes.length > 0 ? outcomes[0].outcome : "";
        for (const t of list) {
          if (t.outcome !== ev) continue;
          if (t.limitMax > 0 && (taken[`${cur}\x00${t.idx}`] || 0) >= t.limitMax) continue;
          let guardsOk = true;
          for (const g of t._raw.taskGuards) {
            if (!g(task)) {
              guardsOk = false;
              break;
            }
          }
          if (!guardsOk) continue;
          chosen = t;
          break;
        }
      }

      if (!chosen) {
        if (curExit !== null) {
          fail(`no transition from machine "${cur}" matched exit "${curExit}"`);
        }
        fail(`no transition from "${cur}" matched the reported outcomes`);
      }

      if (edges.length === 0) {
        if (chosen.outcome) {
          firingOutcome = chosen.outcome;
        } else if (outcomes.length > 0) {
          const uniq = [...new Set(outcomes.map((o) => o.outcome))];
          firingOutcome = uniq.length === 1 ? uniq[0] : chosen.label || uniq.join(",");
        }
      }

      edges.push({ from: cur, transitionIdx: chosen.idx, to: chosen.to });
      const targetSpec = built.graph.states[chosen.to];
      if (!targetSpec) {
        fail(`unknown target state "${chosen.to}"`);
      }
      if (targetSpec.kind === "exit" && targetSpec.parent) {
        // Propagate exit to parent machine.
        cur = targetSpec.parent;
        curExit = chosen.to.slice(targetSpec.parent.length + 1);
        continue;
      }
      if (targetSpec.kind === "machine") {
        let next = targetSpec.initial;
        while (built.graph.states[next] && built.graph.states[next].kind === "machine") {
          next = built.graph.states[next].initial;
        }
        return JSON.stringify({
          next,
          outcome: firingOutcome,
          reroute: "",
          edges,
        });
      }
      return JSON.stringify({
        next: chosen.to,
        outcome: firingOutcome,
        reroute: chosen.to === REROUTED ? rerouteTarget : "",
        edges,
      });
    }
    fail("transition evaluation exceeded maximum nesting depth");
  }

  if (op === "runCode") {
    const info = built.stateValues.get(arg.step);
    if (!info || info.kind !== "code") {
      fail(`state "${arg.step}" is not a code step`);
    }
    const { task, dataStore } = makeTaskProxy(arg.task || {}, true);
    const sh = async (program, args, opts) => {
      if (typeof program !== "string" || program.trim() === "") {
        fail("sh: program must be a non-empty string");
      }
      const argList = Array.isArray(args) ? args.map((x) => String(x)) : [];
      const optObj = opts && typeof opts === "object" ? opts : {};
      const resJSON = await host.sh(JSON.stringify({
        program,
        args: argList,
        cwd: optObj.cwd ? String(optObj.cwd) : "",
        env: optObj.env && typeof optObj.env === "object" ? optObj.env : null,
      }));
      const res = JSON.parse(resJSON);
      if (optObj.check && res.exitCode !== 0) {
        fail(`${program} exited with code ${res.exitCode}${res.stderr ? ": " + res.stderr : ""}`);
      }
      return res;
    };
    sh.must = async (program, args, opts) => {
      const res = await sh(program, args, opts);
      if (res.exitCode !== 0) {
        fail(`${program} exited with code ${res.exitCode}${res.stderr ? ": " + res.stderr : ""}`);
      }
      return res;
    };

    const ret = await info.state._fn(task, sh);
    let outcome = "";
    let rerouteWf = "";
    if (isReroute(ret)) {
      outcome = ret.outcome;
      rerouteWf = ret.workflow;
    } else if (typeof ret === "string") {
      outcome = ret;
    } else {
      fail(`code step "${arg.step}" must return an outcome string or reroute(workflow)`);
    }
    if (!info.state._outcomeSet.has(outcome)) {
      fail(`code step "${arg.step}" returned undeclared outcome "${outcome}"`);
    }
    return JSON.stringify({
      outcome,
      reroute: rerouteWf,
      data: dataStore,
    });
  }

  fail(`unknown internal operation "${op}"`);
}

module.exports = {
  StateMachine,
  State,
  Role,
  limit,
  reroute,
  REROUTED,
  git,
  __dispatch,
};
