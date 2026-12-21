"use strict";

const host = require("_lgtm_host");

const REROUTED = "rerouted";
const LIMIT_SYM = Symbol("lgtm.limit");
const FILE_SYM = Symbol("lgtm.file");
const VALIDATION_ERR_SYM = Symbol("lgtm.validationError");
// A removed SDK name. Probing a step rethrows it, so stale code fails the load.
const REMOVED_SYM = Symbol("lgtm.removed");
// A method a gate does not take. It does not depend on task values, so probing a step rethrows it too; other
// callback errors on the probe's empty task, such as an empty task.reason, are recorded as skipped.
const GATE_MISUSE_SYM = Symbol("lgtm.gateMisuse");

function fail(msg) {
  throw new Error(msg);
}

function markedFail(sym, msg) {
  const err = new Error(msg);
  err[sym] = true;
  throw err;
}

function removed(name, instead) {
  markedFail(REMOVED_SYM, `lgtm SDK v2: ${name} was removed; ${instead}`);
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

function file(path) {
  if (typeof path !== "string" || path.trim() === "") {
    fail("file: path must be a non-empty string");
  }
  return Object.freeze({ [FILE_SYM]: true, path });
}

function isLimit(v) {
  return Boolean(v && typeof v === "object" && v[LIMIT_SYM] === true);
}

function isFile(v) {
  return Boolean(v && typeof v === "object" && v[FILE_SYM] === true);
}

function checkInstruction(where, instructionOrFn) {
  if (
    instructionOrFn !== undefined &&
    typeof instructionOrFn !== "string" &&
    typeof instructionOrFn !== "function"
  ) {
    fail(`${where}: instruction must be a string or function`);
  }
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

  slot(instructionOrFn) {
    checkInstruction(`Role "${this.name}".slot`, instructionOrFn);
    return new Slot(this, instructionOrFn);
  }

  task() {
    removed("Role.task", "use Role.slot");
  }
}

class Slot {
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
      fail("slot.as: slot name must be a string");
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

  addHelper(role, instructionOrFn) {
    if (!(role instanceof Role)) {
      fail("slot.addHelper: first argument must be a Role");
    }
    checkInstruction("slot.addHelper", instructionOrFn);
    this._helpers.push({ role, instruction: instructionOrFn });
    return this;
  }

  helper() {
    removed("slot.helper", "use slot.addHelper");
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

class Step {
  constructor(...slots) {
    if (slots.length === 0) {
      fail("Step requires at least one slot");
    }
    const roleCounts = new Map();
    for (const a of slots) {
      if (!(a instanceof Slot)) {
        fail("Step arguments must be Role.slot(...) slots");
      }
      if (!a._slot) {
        roleCounts.set(a.role.name, (roleCounts.get(a.role.name) || 0) + 1);
      }
    }
    const roleSeen = new Map();
    const slotSet = new Set();
    this._slots = slots.map((a) => {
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
        fail(`duplicate slot "${slot}" in step`);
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
}

class Gate {
  constructor(instructionOrFn) {
    checkInstruction("Gate", instructionOrFn);
    this._instruction = instructionOrFn;
    this._outcomes = [];
    this._outcomeSet = new Set();
  }

  addOutcome(name, meaning) {
    addOutcomeTo(this._outcomes, this._outcomeSet, name, meaning);
    return this;
  }
}

class Workflow {
  constructor(name) {
    if (typeof name !== "string") {
      fail("Workflow name must be a string");
    }
    const segErr = host.checkSegment("workflow", name);
    if (segErr) fail(segErr);
    this.name = name;
    this._place = host.place();
    this._steps = new Map();
    this._stepOrder = [];
    this._exits = new Map();
    this._exitOrder = [];
    this._start = null;
    this._transitions = new Map();
    this._worktree = null;
    this._worktreePlace = "";
  }

  setWorktree(templateOrFn) {
    if (typeof templateOrFn !== "string" && typeof templateOrFn !== "function") {
      fail("setWorktree: argument must be a string template or function");
    }
    if (typeof templateOrFn === "string" && templateOrFn.trim() === "") {
      fail("setWorktree: template must not be empty");
    }
    this._worktree = templateOrFn;
    this._worktreePlace = host.place();
    return this;
  }

  addStep(name, step) {
    if (typeof name !== "string") {
      fail("addStep: name must be a string");
    }
    const stepErr = host.checkStep(name);
    if (stepErr) fail(stepErr);
    if (this._steps.has(name) || this._exits.has(name)) {
      fail(`step "${name}" is already declared in "${this.name}"`);
    }
    if (!(step instanceof Step) && !(step instanceof Gate) && !(step instanceof Workflow)) {
      fail(`addStep "${name}": value must be a Step, Gate or Workflow`);
    }
    this._steps.set(name, { value: step, place: host.place() });
    this._stepOrder.push(name);
    return this;
  }

  addExit(name) {
    if (typeof name !== "string") {
      fail("addExit: name must be a string");
    }
    const exitErr = host.checkSegment("exit", name);
    if (exitErr) fail(exitErr);
    if (this._steps.has(name) || this._exits.has(name)) {
      fail(`exit "${name}" is already declared in "${this.name}"`);
    }
    this._exits.set(name, { name, place: host.place() });
    this._exitOrder.push(name);
    return this;
  }

  setStartStep(name) {
    if (typeof name !== "string" || !this._steps.has(name)) {
      fail(`setStartStep: "${name}" is not a declared step in "${this.name}"`);
    }
    this._start = name;
    return this;
  }

  addTransition(from, to, condition, ...guards) {
    if (typeof from !== "string" || !this._steps.has(from)) {
      fail(`addTransition: source step "${from}" is not declared in "${this.name}"`);
    }
    if (typeof to !== "string" || (!this._steps.has(to) && !this._exits.has(to))) {
      fail(`addTransition: target "${to}" is not declared in "${this.name}"`);
    }
    const src = this._steps.get(from).value;
    const isAgent = src instanceof Step;
    const isGate = src instanceof Gate;

    let outcome = "";
    let conditionFn = null;
    if (typeof condition === "string") {
      if (condition.trim() === "") {
        fail(`addTransition from "${from}": outcome must not be empty`);
      }
      outcome = condition;
    } else if (typeof condition === "function") {
      if (!isAgent) {
        fail(`addTransition from "${from}": predicate conditions are only supported on agent steps`);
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
        if (isGate) {
          fail(`addTransition from gate "${from}": limit() is not allowed on gates`);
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

  addState() {
    removed("Workflow.addState", "use addStep");
  }

  setStartState() {
    removed("Workflow.setStartState", "use setStartStep");
  }

  addCheck() {
    removed("Workflow.addCheck", "give a step its programs with brief.addCommand");
  }
}

class BriefBuilder {
  constructor(kind, slot, role) {
    this._kind = kind;
    this._slot = slot || "";
    this._role = role || "";
    this._dynamicSkipped = false;
    this._dynamicError = "";
    this._helpers = [];
    this._reset();
  }

  _reset() {
    this._soul = "";
    this._resumeRole = "";
    this._resumeInWorkflow = false;
    this._interactive = false;
    this._items = [];
    this._commands = [];
  }

  _agentOnly(method) {
    if (this._kind === "gate") {
      markedFail(GATE_MISUSE_SYM, `gate brief: ${method} applies only to an agent launch`);
    }
  }

  addInstruction(textOrFile) {
    if (isFile(textOrFile)) {
      this._items.push({ kind: "file", value: textOrFile.path });
    } else if (typeof textOrFile === "string" && textOrFile !== "") {
      this._items.push({ kind: "text", value: textOrFile });
    } else {
      fail("brief.addInstruction: argument must be a non-empty string or file(path)");
    }
    return this;
  }

  addSkill(name) {
    this._agentOnly("addSkill");
    if (typeof name !== "string" || name.trim() === "") {
      fail("brief.addSkill: name must be a non-empty string");
    }
    this._items.push({ kind: "skill", value: name });
    return this;
  }

  addAttachment(pathOrPaths) {
    const add = (v) => {
      if (v === null || v === undefined || v === "") return;
      if (Array.isArray(v)) {
        for (const item of v) add(item);
        return;
      }
      const s = String(v);
      if (s !== "") {
        this._items.push({ kind: "attachment", value: s });
      }
    };
    add(pathOrPaths);
    return this;
  }

  setSoul(path) {
    this._agentOnly("setSoul");
    if (typeof path !== "string" || path.trim() === "") {
      fail("brief.setSoul: path must be a non-empty string");
    }
    this._soul = path;
    return this;
  }

  addCommand(program, args) {
    if (typeof program !== "string" || program.trim() === "") {
      fail("brief.addCommand: program must be a non-empty string");
    }
    const argList = [];
    if (args !== undefined) {
      if (!Array.isArray(args)) {
        fail(`brief.addCommand "${program}": args must be an array of strings`);
      }
      for (const a of args) {
        if (typeof a !== "string") {
          fail(`brief.addCommand "${program}": args entries must be strings`);
        }
        argList.push(a);
      }
    }
    this._commands.push(argList.length > 0 ? { program, args: argList } : { program });
    return this;
  }

  addLaunchInstruction(text) {
    this._agentOnly("addLaunchInstruction");
    if (typeof text !== "string" || text.trim() === "") {
      fail("brief.addLaunchInstruction: text must be a non-empty string");
    }
    this._items.push({ kind: "launch-instruction", value: text });
    return this;
  }

  addHelper(role, instructionOrFn) {
    this._agentOnly("addHelper");
    if (!(role instanceof Role)) {
      fail("brief.addHelper: first argument must be a Role");
    }
    if (
      instructionOrFn !== undefined &&
      typeof instructionOrFn !== "string" &&
      typeof instructionOrFn !== "function"
    ) {
      fail("brief.addHelper: instruction must be a string or function");
    }
    this._helpers.push({ role, instruction: instructionOrFn });
    return this;
  }

  resume(roleOrName, opts) {
    this._agentOnly("resume");
    let name = "";
    if (roleOrName instanceof Role) {
      name = roleOrName.name;
    } else if (typeof roleOrName === "string" && roleOrName.trim() !== "") {
      name = roleOrName;
    } else {
      fail("brief.resume: first argument must be a Role or a role name");
    }
    this._resumeRole = name;
    this._resumeInWorkflow = Boolean(opts && opts.inWorkflow);
    return this;
  }

  setInteractive() {
    this._agentOnly("setInteractive");
    this._interactive = true;
    return this;
  }

  clear() {
    this._reset();
    this._dynamicSkipped = false;
    this._dynamicError = "";
    return this;
  }

  clearHelpers() {
    this._helpers = [];
    return this;
  }

  read() {
    removed("brief.read", "use addInstruction(file(path))");
  }

  say() {
    removed("brief.say", "use addInstruction(text)");
  }

  skill() {
    removed("brief.skill", "use addSkill");
  }

  attach() {
    removed("brief.attach", "use addAttachment");
  }

  soul() {
    removed("brief.soul", "use setSoul");
  }

  command() {
    removed("brief.command", "the harness of a role comes from harnesses in settings");
  }

  continue() {
    removed("brief.continue", "use resume(role)");
  }

  interactive() {
    removed("brief.interactive", "use setInteractive");
  }

  helper() {
    removed("brief.helper", "use addHelper");
  }

  toJSON(resolvedHelpers) {
    return {
      kind: this._kind,
      slot: this._slot,
      role: this._role,
      soul: this._soul,
      resumeRole: this._resumeRole,
      resumeInWorkflow: this._resumeInWorkflow,
      interactive: this._interactive,
      dynamicSkipped: this._dynamicSkipped,
      dynamicError: this._dynamicError,
      items: this._items,
      commands: this._commands,
      helpers: resolvedHelpers || [],
    };
  }
}

function makeTask(tc) {
  const answersMap = tc.answers || {};
  const allAnswers = [];
  if (Array.isArray(tc.allAnswers)) {
    for (const a of tc.allAnswers) allAnswers.push(a);
  } else {
    for (const k of Object.keys(answersMap)) {
      for (const a of answersMap[k] || []) allAnswers.push(a);
    }
  }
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
    lastBrief() {
      removed("task.lastBrief", "use brief.resume(role)");
    },
    get() {
      removed("task.get", "task data is gone; a step's commands give its agents what a program found");
    },
    set() {
      removed("task.set", "task data is gone; a step's commands give its agents what a program found");
    },
  };
  Object.defineProperty(taskObj, "data", {
    enumerable: false,
    get() {
      removed("task.data", "task data is gone; a step's commands give its agents what a program found");
    },
  });
  return Object.freeze(taskObj);
}

function makeResultsView(entries, allowedOutcomes, slots, probeHooks) {
  const checkOutcome = (o) => {
    if (typeof o !== "string" || !allowedOutcomes.has(o)) {
      const msg = `outcome "${o}" is not declared on this step`;
      if (probeHooks && probeHooks.onValidationError) {
        probeHooks.onValidationError(msg);
      }
      validationFail(msg);
    }
    if (probeHooks && probeHooks.onOutcomeRef) {
      probeHooks.onOutcomeRef(o);
    }
  };
  const frozenEntries = Object.freeze(entries.map((e) => Object.freeze(Object.assign({}, e))));
  const view = {
    outcomes: frozenEntries,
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
      let n = 0;
      for (const e of entries) {
        if (e.outcome === o) n++;
      }
      return n;
    },
  };
  if (slots) {
    view.of = (slotOrRole) => {
      const name = slotOrRole instanceof Role ? slotOrRole.name : String(slotOrRole);
      let matched = slots.filter((a) => a.slot === name);
      if (matched.length === 0) {
        matched = slots.filter((a) => a.role.name === name);
      }
      if (matched.length === 0) {
        const msg = `unknown slot or role "${name}" in results.of(...)`;
        if (probeHooks && probeHooks.onValidationError) {
          probeHooks.onValidationError(msg);
        }
        validationFail(msg);
      }
      const subSlots = new Set(matched.map((a) => a.slot));
      const subAllowed = new Set();
      for (const a of matched) {
        for (const o of a.outcomeSet) subAllowed.add(o);
      }
      const subEntries = entries.filter((e) => subSlots.has(e.slot));
      return makeResultsView(subEntries, subAllowed, null, probeHooks);
    };
  }
  return Object.freeze(view);
}

function flattenAndValidate(root) {
  const steps = {};
  const order = [];
  const transitions = {};
  const stepValues = new Map();
  const at = (place) => (place ? place + ": " : "");

  function exitKey(parent, exitName) {
    return parent ? `${parent}/${exitName}` : exitName;
  }

  function visitWorkflow(wf, parentName) {
    if (parentName && wf._worktree !== null) {
      fail(`${at(wf._worktreePlace)}nested workflow "${parentName}" must not call setWorktree (top-level only)`);
    }
    if (!wf._start) {
      fail(`${at(wf._place)}workflow "${wf.name}" has no start step`);
    }
    if (wf._exitOrder.length === 0) {
      fail(`${at(wf._place)}workflow "${wf.name}" has no exit`);
    }

    for (const name of wf._stepOrder) {
      const entry = wf._steps.get(name);
      if (steps[name]) {
        fail(`${at(entry.place)}duplicate step name "${name}" across workflows`);
      }
      const val = entry.value;
      order.push(name);
      if (val instanceof Workflow) {
        steps[name] = { name, parent: parentName, kind: "workflow", startStep: val._start, place: entry.place };
        stepValues.set(name, { kind: "workflow", wf: val, place: entry.place });
        visitWorkflow(val, name);
      } else if (val instanceof Step) {
        const slotSpecs = val._slots.map((a) => {
          if (a.outcomes.length === 0) {
            fail(`${at(entry.place)}slot "${a.slot}" at step "${name}" declares no outcomes`);
          }
          return {
            slot: a.slot,
            role: a.role.name,
            outcomes: a.outcomes.map((o) => ({ name: o.name, meaning: o.meaning, place: o.place })),
          };
        });
        steps[name] = { name, parent: parentName, kind: "agent", slots: slotSpecs, place: entry.place };
        stepValues.set(name, { kind: "agent", step: val, place: entry.place });
      } else {
        if (val._outcomes.length === 0) {
          fail(`${at(entry.place)}gate "${name}" declares no outcomes`);
        }
        steps[name] = {
          name,
          parent: parentName,
          kind: "gate",
          outcomes: val._outcomes.map((o) => ({ name: o.name, meaning: o.meaning, place: o.place })),
          place: entry.place,
        };
        stepValues.set(name, { kind: "gate", step: val, place: entry.place });
      }
    }

    for (const exName of wf._exitOrder) {
      const ex = wf._exits.get(exName);
      const key = exitKey(parentName, exName);
      if (steps[key]) {
        fail(`${at(ex.place)}duplicate step or exit name "${key}"`);
      }
      order.push(key);
      steps[key] = { name: key, parent: parentName, kind: "exit", place: ex.place };
    }

    for (const from of wf._stepOrder) {
      const rawList = wf._transitions.get(from) || [];
      const srcInfo = stepValues.get(from);
      const list = rawList.map((t, idx) => {
        const toKey = wf._exits.has(t.to) ? exitKey(parentName, t.to) : t.to;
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

      if (srcInfo.kind === "workflow") {
        const child = srcInfo.wf;
        const handledExits = new Set();
        for (const t of list) {
          if (!child._exits.has(t.outcome)) {
            fail(`${at(t.place)}transition from "${from}" on "${t.outcome}" does not match any exit of "${from}"`);
          }
          handledExits.add(t.outcome);
        }
        for (const exName of child._exitOrder) {
          if (!handledExits.has(exName)) {
            const ex = child._exits.get(exName);
            fail(`${at(ex.place)}exit "${exName}" of workflow "${from}" has no outgoing transition`);
          }
        }
      } else if (srcInfo.kind === "gate") {
        if (list.length === 0) {
          fail(`${at(srcInfo.place)}gate "${from}" has no outgoing transitions`);
        }
        const declared = srcInfo.step._outcomeSet;
        const covered = new Set();
        for (const t of list) {
          if (!declared.has(t.outcome)) {
            fail(`${at(t.place)}transition from "${from}" names undeclared outcome "${t.outcome}"`);
          }
          covered.add(t.outcome);
          const toStep = steps[t.to];
          const toBase = toStep && toStep.parent ? t.to.slice(toStep.parent.length + 1) : t.to;
          const toRerouted = Boolean(toStep && toStep.kind === "exit" && toBase === REROUTED);
          if (t.outcome === REROUTED && !toRerouted) {
            fail(`${at(t.place)}rerouted transition from "${from}" must target a "rerouted" exit`);
          }
          if (toRerouted && t.outcome !== REROUTED) {
            fail(`${at(t.place)}transition from "${from}" to "${t.to}" must carry outcome "rerouted"`);
          }
        }
        for (const o of srcInfo.step._outcomes) {
          if (!covered.has(o.name)) {
            fail(`${at(o.place)}declared outcome "${o.name}" at gate "${from}" has no transition`);
          }
        }
      } else {
        if (list.length === 0) {
          fail(`${at(srcInfo.place)}step "${from}" has no outgoing transitions`);
        }
        validateAgentStepTransitions(from, srcInfo.step._slots, list, steps);
      }
    }
  }

  visitWorkflow(root, "");

  let startLeaf = root._start;
  while (steps[startLeaf] && steps[startLeaf].kind === "workflow") {
    startLeaf = steps[startLeaf].startStep;
  }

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
      name: root.name,
      startStep: startLeaf,
      topStart: root._start,
      order,
      steps,
      transitions: cleanTransitions,
      hasWorktree: root._worktree !== null,
    },
    stepValues,
    transitions,
  };
}

function buildProbeVectors(slots) {
  let product = 1;
  for (const a of slots) {
    product *= a.outcomes.length;
    if (product > 256) break;
  }
  if (product <= 256) {
    let vectors = [[]];
    for (const a of slots) {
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

  // Representative vectors strictly from each slot's own declared set D_i.
  const vectors = [];
  const seen = new Set();
  const push = (vec) => {
    const key = vec.join("\x00");
    if (!seen.has(key)) {
      seen.add(key);
      vectors.push(vec);
    }
  };
  const defaults = slots.map((a) => a.outcomes[0].name);
  push(defaults);
  for (let i = 0; i < slots.length; i++) {
    for (const o of slots[i].outcomes) {
      // Single-slot deviating vector.
      const v1 = defaults.slice();
      v1[i] = o.name;
      push(v1);
      // Homogeneous where possible.
      const v2 = slots.map((a) => (a.outcomeSet.has(o.name) ? o.name : a.outcomes[0].name));
      push(v2);
    }
  }
  return { exact: false, vectors };
}

function makeShortCircuitProbe(boolVal, allowedOutcomes, slots, allowOf, recordCall, prefix, probeHooks) {
  const checkOutcome = (o) => {
    if (typeof o !== "string" || !allowedOutcomes.has(o)) {
      const msg = `outcome "${o}" is not declared on this step`;
      if (probeHooks && probeHooks.onValidationError) {
        probeHooks.onValidationError(msg);
      }
      validationFail(msg);
    }
    if (probeHooks && probeHooks.onOutcomeRef) {
      probeHooks.onOutcomeRef(o);
    }
  };
  const note = (method, o) => {
    if (recordCall) {
      recordCall(`${prefix || ""}${method}(${o})`);
    }
  };
  const dummyEntries = Object.freeze(
    (slots || []).map((a) =>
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
    outcomes: dummyEntries,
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
      return boolVal ? 1 : 0;
    },
  };
  if (allowOf) {
    view.of = (slotOrRole) => {
      const name = slotOrRole instanceof Role ? slotOrRole.name : String(slotOrRole);
      let matched = slots.filter((a) => a.slot === name);
      if (matched.length === 0) {
        matched = slots.filter((a) => a.role.name === name);
      }
      if (matched.length === 0) {
        const msg = `unknown slot or role "${name}" in results.of(...)`;
        if (probeHooks && probeHooks.onValidationError) {
          probeHooks.onValidationError(msg);
        }
        validationFail(msg);
      }
      const subAllowed = new Set();
      for (const a of matched) {
        for (const o of a.outcomeSet) subAllowed.add(o);
      }
      return makeShortCircuitProbe(boolVal, subAllowed, matched, false, recordCall, `of(${name}).`, probeHooks);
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
    if (
      recordedTerms.length === 1 &&
      /^(?:of\([^()]+\)\s*\.\s*)?(?:all|any|none|count)\([^()]+\)$/.test(expr)
    ) {
      return recordedTerms[0];
    }
    if (expr.length > 0 && expr.length <= 120) {
      return expr;
    }
  }
  if (recordedTerms.length > 0) {
    return recordedTerms.join(", ");
  }
  return "";
}

function validateAgentStepTransitions(from, slots, list, steps) {
  const unionDeclared = new Set();
  for (const a of slots) {
    for (const o of a.outcomeSet) unionDeclared.add(o);
  }
  const { vectors } = buildProbeVectors(slots);
  const entrySets = vectors.map((vec) =>
    slots.map((a, i) => ({
      slotIdx: i,
      slot: a.slot,
      role: a.role.name,
      model: "",
      outcome: vec[i],
      answer: "",
      reroute: vec[i] === REROUTED ? "target" : "",
    }))
  );
  const covered = slots.map(() => new Set());

  for (const t of list) {
    const raw = t._raw;
    const toStep = steps[t.to];
    const toBase = toStep && toStep.parent ? t.to.slice(toStep.parent.length + 1) : t.to;
    const toRerouted = Boolean(toStep && toStep.kind === "exit" && toBase === REROUTED);

    if (!raw.conditionFn) {
      // A static outcome string on an agent step matches results.all(outcome),
      // so every slot's declared outcome set D_i must contain it.
      for (const a of slots) {
        if (!a.outcomeSet.has(t.outcome)) {
          fail(
            `${t.place ? t.place + ": " : ""}transition from "${from}" on "${t.outcome}" is not declared by slot "${a.slot}"`
          );
        }
      }
      if (t.outcome === REROUTED && !toRerouted) {
        fail(`${t.place ? t.place + ": " : ""}rerouted transition from "${from}" must target a "rerouted" exit`);
      }
      if (toRerouted && t.outcome !== REROUTED) {
        fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" must carry outcome "rerouted"`);
      }
      for (let i = 0; i < slots.length; i++) {
        covered[i].add(t.outcome);
      }
      continue;
    }

    if (toRerouted && !unionDeclared.has(REROUTED)) {
      fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" requires outcome "${REROUTED}" to be declared on "${from}"`);
    }

    // Probe short-circuit boolean branches (false/true; count yields 0/1) to validate
    // reached outcome/slot/role calls and record resolved terms for diagram labels.
    const recordedTerms = [];
    const seenTerms = new Set();
    const recordCall = (term) => {
      if (!seenTerms.has(term)) {
        seenTerms.add(term);
        recordedTerms.push(term);
      }
    };
    const referencedOutcomes = new Set();
    let probeValidationErr = null;
    const probeHooks = {
      onOutcomeRef: (o) => referencedOutcomes.add(o),
      onValidationError: (msg) => {
        if (!probeValidationErr) {
          probeValidationErr = msg;
        }
      },
    };
    for (const boolVal of [false, true]) {
      try {
        raw.conditionFn(makeShortCircuitProbe(boolVal, unionDeclared, slots, true, recordCall, "", probeHooks));
      } catch (err) {
        if (probeValidationErr) {
          fail(`${t.place ? t.place + ": " : ""}${probeValidationErr}`);
        }
        if (err && err[VALIDATION_ERR_SYM]) {
          fail(`${t.place ? t.place + ": " : ""}${err.message}`);
        }
      }
      if (probeValidationErr) {
        fail(`${t.place ? t.place + ": " : ""}${probeValidationErr}`);
      }
    }

    // Probe multiplicity-1 vectors (exact Cartesian product up to 256 combinations,
    // sampled representative vectors above 256) to check outcome coverage and
    // rerouted-exit rules; task advance and Walk enforce reroute targets at runtime.
    let everTrue = false;
    let trueWithoutRerouted = false;
    for (const entries of entrySets) {
      const resView = makeResultsView(entries, unionDeclared, slots, probeHooks);
      let matched = false;
      try {
        matched = Boolean(raw.conditionFn(resView));
      } catch (err) {
        if (probeValidationErr) {
          fail(`${t.place ? t.place + ": " : ""}${probeValidationErr}`);
        }
        fail(`${t.place ? t.place + ": " : ""}${err && err.message ? err.message : String(err)}`);
      }
      if (probeValidationErr) {
        fail(`${t.place ? t.place + ": " : ""}${probeValidationErr}`);
      }
      if (matched) {
        everTrue = true;
        if (!entries.some((e) => e.outcome === REROUTED)) {
          trueWithoutRerouted = true;
        }
        for (const e of entries) {
          covered[e.slotIdx].add(e.outcome);
        }
      }
    }
    if (toRerouted && trueWithoutRerouted) {
      fail(`${t.place ? t.place + ": " : ""}transition from "${from}" to "${t.to}" can fire without a "rerouted" outcome`);
    }
    if (
      !toRerouted &&
      (referencedOutcomes.has(REROUTED) || referencedOutcomes.size === 0) &&
      everTrue &&
      !trueWithoutRerouted
    ) {
      fail(`${t.place ? t.place + ": " : ""}rerouted transition from "${from}" must target a "rerouted" exit`);
    }
    if (!t.label) {
      const derived = derivePredicateLabel(raw.conditionFn, recordedTerms);
      if (derived) {
        t.label = derived;
      }
    }
  }

  for (let i = 0; i < slots.length; i++) {
    const a = slots[i];
    for (const o of a.outcomes) {
      if (!covered[i].has(o.name)) {
        fail(
          `${o.place ? o.place + ": " : ""}declared outcome "${o.name}" on "${a.slot}" at step "${from}" has no matching transition`
        );
      }
    }
  }
}

function runInstruction(fnOrStr, b, task) {
  if (typeof fnOrStr === "string") {
    b.addInstruction(fnOrStr);
  } else if (typeof fnOrStr === "function") {
    fnOrStr(b, task);
  }
}

// buildStepBriefs evaluates the briefs of a step. In probe mode a removed name or a gate misuse is rethrown, while
// any other error, such as an argument check on the empty task's values, is recorded on the brief as skipped.
function buildStepBriefs(info, task, probeMode) {
  const run = (b, fn) => {
    if (!probeMode) {
      fn();
      return false;
    }
    try {
      fn();
      return false;
    } catch (e) {
      if (e && (e[REMOVED_SYM] || e[GATE_MISUSE_SYM])) throw e;
      b._dynamicSkipped = true;
      b._dynamicError = b._dynamicError || (e && e.message ? e.message : String(e));
      return true;
    }
  };

  if (info.kind === "gate") {
    const b = new BriefBuilder("gate", "", "");
    const skipped = run(b, () => runInstruction(info.step._instruction, b, task));
    return { briefs: [b.toJSON([])], dynamicSkipped: skipped };
  }
  if (info.kind !== "agent") {
    return { briefs: [], dynamicSkipped: false };
  }

  const slots = info.step._slots;
  const usedSlots = new Set(slots.map((a) => a.slot));
  const builders = [];
  let anyDynamicSkipped = false;

  for (const a of slots) {
    const b = new BriefBuilder("assignment", a.slot, a.role.name);
    if (a.role._initFn) {
      anyDynamicSkipped = run(b, () => a.role._initFn(b, task)) || anyDynamicSkipped;
    }
    for (const h of a.helpers) {
      b._helpers.push(h);
    }
    anyDynamicSkipped = run(b, () => runInstruction(a.instruction, b, task)) || anyDynamicSkipped;
    builders.push({ slot: a, builder: b });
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
  for (const { slot, builder } of builders) {
    const helperJSONs = [];
    // A role helping one launch twice or more gets a number per helper, as a role seated twice does.
    const perLaunch = new Map();
    for (const h of builder._helpers) {
      perLaunch.set(h.role.name, (perLaunch.get(h.role.name) || 0) + 1);
    }
    const seen = new Map();
    for (const h of builder._helpers) {
      let hSlot = h.role.name;
      if (usedSlots.has(hSlot) || helperRoleCounts.get(h.role.name) > 1 || stepSlots.has(hSlot)) {
        hSlot = `${slot.slot}-${h.role.name}`;
      }
      if (perLaunch.get(h.role.name) > 1) {
        const n = (seen.get(h.role.name) || 0) + 1;
        seen.set(h.role.name, n);
        hSlot = `${slot.slot}-${h.role.name}-${n}`;
      }
      const hSlotErr = host.checkRoleOrSlot("helper slot", hSlot);
      if (hSlotErr) fail(hSlotErr);
      if (stepSlots.has(hSlot)) {
        fail(`duplicate helper slot "${hSlot}" at step`);
      }
      stepSlots.add(hSlot);

      const hb = new BriefBuilder("helper", hSlot, h.role.name);
      if (h.role._initFn) {
        anyDynamicSkipped = run(hb, () => h.role._initFn(hb, task)) || anyDynamicSkipped;
      }
      anyDynamicSkipped = run(hb, () => runInstruction(h.instruction, hb, task)) || anyDynamicSkipped;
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
  const wf = mod.workflow();
  if (!(wf instanceof Workflow)) {
    fail("exports.workflow() must return a Workflow");
  }
  return { library: false, description: mod.description, wf };
}

// probeStart evaluates the briefs of the step a new task enters, with the empty task it enters with, so that a removed
// name or a gate misuse in them fails the load.
function probeStart(built) {
  const info = built.stepValues.get(built.graph.startStep);
  if (info) {
    buildStepBriefs(info, makeTask({}), true);
  }
}

async function __dispatch(mod, op, argJSON) {
  const arg = argJSON ? JSON.parse(argJSON) : {};

  if (op === "inspect") {
    const loaded = loadWorkflow(mod);
    if (loaded.library) {
      return JSON.stringify({ library: true });
    }
    probeStart(flattenAndValidate(loaded.wf));
    return JSON.stringify({ library: false, description: loaded.description });
  }

  const loaded = loadWorkflow(mod);
  if (loaded.library) {
    fail("module exports neither description nor workflow");
  }
  const { description, wf } = loaded;
  const built = flattenAndValidate(wf);

  if (op === "build") {
    probeStart(built);
    return JSON.stringify({ description, graph: built.graph });
  }

  if (op === "worktree") {
    if (wf._worktree === null) {
      return JSON.stringify({ worktree: "" });
    }
    const task = makeTask(arg.task || {});
    let wt;
    if (typeof wf._worktree === "function") {
      wt = wf._worktree(task);
    } else {
      wt = wf._worktree.replace(/\{id\}/g, task.id);
    }
    if (typeof wt !== "string") {
      fail("setWorktree must return a string");
    }
    return JSON.stringify({ worktree: wt });
  }

  if (op === "enter" || op === "probeEnter") {
    const info = built.stepValues.get(arg.step);
    if (!info) {
      fail(`unknown step "${arg.step}"`);
    }
    const res = buildStepBriefs(info, makeTask(arg.task || {}), op === "probeEnter");
    return JSON.stringify(res);
  }

  if (op === "evaluate") {
    const task = makeTask(arg.task || {});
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
      const info = built.stepValues.get(cur);
      if (!info) {
        fail(`unknown step "${cur}"`);
      }
      const list = built.transitions[cur] || [];
      let chosen = null;

      if (curExit !== null) {
        // Evaluating the parent workflow's transitions for a nested exit.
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
        for (const a of info.step._slots) {
          for (const o of a.outcomeSet) unionDeclared.add(o);
        }
        const resView = makeResultsView(outcomes, unionDeclared, info.step._slots);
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
        // gate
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
          fail(`no transition from workflow "${cur}" matched exit "${curExit}"`);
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
      const targetSpec = built.graph.steps[chosen.to];
      if (!targetSpec) {
        fail(`unknown target step "${chosen.to}"`);
      }
      if (targetSpec.kind === "exit" && targetSpec.parent) {
        // Propagate the exit to the parent workflow.
        cur = targetSpec.parent;
        curExit = chosen.to.slice(targetSpec.parent.length + 1);
        continue;
      }
      if (targetSpec.kind === "workflow") {
        let next = targetSpec.startStep;
        while (built.graph.steps[next] && built.graph.steps[next].kind === "workflow") {
          next = built.graph.steps[next].startStep;
        }
        return JSON.stringify({
          next,
          outcome: firingOutcome,
          reroute: "",
          edges,
        });
      }
      const isTopReroutedExit = targetSpec.kind === "exit" && !targetSpec.parent && chosen.to === REROUTED;
      return JSON.stringify({
        next: chosen.to,
        outcome: firingOutcome,
        reroute: isTopReroutedExit ? rerouteTarget : "",
        edges,
      });
    }
    fail("transition evaluation exceeded maximum nesting depth");
  }

  fail(`unknown internal operation "${op}"`);
}

module.exports = {
  Workflow,
  Step,
  Gate,
  Role,
  limit,
  file,
  REROUTED,
  __dispatch,
};

for (const [name, instead] of [
  ["StateMachine", "use Workflow"],
  ["State", "use Step, Gate or a nested Workflow"],
  ["reroute", "a code step no longer exists; an agent or a gate reports REROUTED"],
  ["git", "give a step its programs with brief.addCommand"],
]) {
  Object.defineProperty(module.exports, name, {
    enumerable: false,
    get() {
      removed(name, instead);
    },
  });
}
