<script setup lang="ts">
import SchemaPicker from "./SchemaPicker.vue";
import { computed, ref, watch } from "vue";
import {
  ArrowRightLeft,
  Search,
  CircleCheck,
  Ellipsis,
  ChevronLeft,
  Files,
  CalendarClock,
  ChevronRight,
  Clock3,
} from "lucide-vue-next";
import {
  amount,
  connectionNames,
  instance,
  stamp,
  cycle,
  freshJob,
  type Job,
  type OperationsState,
} from "./operations";
const props = defineProps<{
  state: OperationsState;
  showRuns: boolean;
  seed?: { ids: string[]; sync: boolean };
  busy: boolean;
  api: (q: unknown) => Promise<Response>;
  act: (a: string, q: object, msg: string) => Promise<boolean | undefined>;
  go: (page: number) => void;
}>();
const jobs = computed(() => props.state.Jobs);
const search = ref("");
const step = ref(1);
const periods = {
  never: "从不",
  daily: "每天",
  weekly: "每周",
  hourly: "按小时",
};
const filtered = computed(() =>
  jobs.value.filter((j) =>
    [
      j.Name,
      destination(j.Source),
      source(j.Source)?.DB,
      j.Target ? destination(j.Target) : where(j),
      source(j.Target || "")?.DB,
    ]
      .join(" ")
      .toLowerCase()
      .includes(search.value.trim().toLowerCase()),
  ),
);
function shortDate(value: string) {
  const d = new Date(value);
  return (
    (d.toDateString() === new Date().toDateString()
      ? "今天"
      : d.getMonth() + 1 + "/" + d.getDate()) +
    " " +
    d.toTimeString().slice(0, 5)
  );
}
function back() {
  if (step.value === 1 || draft.value?.ID) draft.value = undefined;
  else step.value = 1;
  window.scrollTo(0, 0);
}
function advance() {
  const j = draft.value;
  if (!j || !selected.value.length) return;
  if (!j.Name)
    j.Name =
      selected.value.length > 1
        ? "文件备份"
        : (source(j.Source)?.DB || "").slice(0, 20) + " 备份";
  if (
    copying.value &&
    selected.value.some((id) => !left.value.some((d) => d.ID === id))
  ) {
    from.value = "";
    matchTargets();
  }
  step.value = 2;
  window.scrollTo(0, 0);
}

const draft = ref<Job>();
watch(draft, (j) => {
  if (!j) {
    search.value = "";
    window.scrollTo(0, 0);
  }
});
const expanded = ref("");
defineExpose({ draft, edit });
watch(
  () => props.showRuns,
  (active) => {
    draft.value = undefined;
    if (!active) historyID.value = "";
    limit.value = 10;
    expanded.value = "";
    remove.value = undefined;
  },
);
const historyID = ref("");
const limit = ref(10);
const preview = ref<string[]>([]);
const fault = ref("");
const remove = ref<Job>();
const runs = computed(() =>
  props.state.Runs.filter(
    (r) => !historyID.value || r.JobID === historyID.value,
  ),
);
const source = (id: string) => props.state.Sources.find((d) => d.ID === id);
const where = (j: Job) =>
  (props.state.Locations.find((l) => l.ID === j.Store)?.Name || "未知位置") +
  (j.Folder ? " / " + j.Folder : "");
const last = (j: Job) => props.state.Runs.find((r) => r.JobID === j.ID);
const lastGood = (j: Job) =>
  props.state.Files.find((f) => f.JobID === j.ID && !f.Trash && !f.Unavailable);
const copying = ref(false),
  from = ref(""),
  to = ref(""),
  selected = ref<string[]>([]),
  confirmed = ref<Record<string, boolean>>({}),
  targets = ref<Record<string, string>>({}),
  startNow = ref(false);
const displayName = computed(() => connectionNames(props.state.Sources));
const instances = computed(() =>
  Array.from(
    new Map(props.state.Sources.map((d) => [instance(d), d])).values(),
  ),
);
const left = computed(() =>
  props.state.Sources.filter((d) => !from.value || instance(d) === from.value),
);
const right = computed(() =>
  props.state.Sources.filter((d) => instance(d) === to.value),
);
const pairs = computed(() =>
  selected.value.map((id) => {
    const target = targets.value[id] || "";
    return {
      Source: id,
      Target: target,
      Confirm: confirmed.value[id] ? source(target)?.DB : "",
    };
  }),
);
const incomplete = computed(
  () =>
    copying.value &&
    (!pairs.value.length ||
      pairs.value.some(
        (p) =>
          !source(p.Target)?.AllowOverwrite || sameSchema(p.Source, p.Target),
      ) ||
      new Set(pairs.value.map((p) => p.Target)).size !== pairs.value.length),
);
function sameSchema(a: string, b: string) {
  const x = source(a),
    y = source(b);
  return (
    !!x && !!y && x.UUID === y.UUID && x.DB.toLowerCase() === y.DB.toLowerCase()
  );
}
const rules = [
  {
    title: "仅写空库",
    hint: "目标已有表时只保存源库归档，跳过本次写入。计划继续执行。",
  },
  {
    title: "目标变化时暂停",
    hint: "首次执行会覆盖全部表。之后检测到目标变化时，保留源归档并暂停计划。",
  },
  {
    title: "始终覆盖",
    hint: "每次都替换目标全部表，目标独有的数据和开发改动会丢失。",
  },
];
const rule = (j: Job) => (j.EmptyOnly ? 0 : j.ProtectChanges ? 1 : 2);
function setRule(j: Job, k: number) {
  j.EmptyOnly = k === 0;
  j.ProtectChanges = k === 1;
  confirmed.value = {};
}
function chooseMode(sync: boolean) {
  const j = draft.value;
  if (!j || j.ID || sync === copying.value) return;
  const d = source(j.Source);
  copying.value = sync;
  j.Target = "";
  j.EmptyOnly = sync;
  j.ProtectChanges = false;
  if (
    d &&
    [d.DB.slice(0, 20) + " 同步", d.DB.slice(0, 20) + " 备份"].includes(j.Name)
  )
    j.Name = d.DB.slice(0, 20) + (sync ? " 同步" : " 备份");
  else if (["", "单向同步", "文件备份"].includes(j.Name))
    j.Name = sync ? "单向同步" : "文件备份";
  from.value =
    sync &&
    d &&
    selected.value.every(
      (id) => source(id) && instance(source(id)!) === instance(d),
    )
      ? instance(d)
      : "";
  to.value = "";

  matchTargets();
}
function matchTargets() {
  targets.value = Object.fromEntries(
    left.value.map((d) => [
      d.ID,
      right.value.find(
        (t) => t.DB === d.DB && t.AllowOverwrite && !sameSchema(d.ID, t.ID),
      )?.ID || "",
    ]),
  );
  confirmed.value = {};
}
function switchEnds() {
  const old = from.value;
  from.value = to.value;
  to.value = old;
  selected.value = [];
  matchTargets();
}
function changeCycle(j: Job) {
  if (j.Cycle !== "never") return;
  startNow.value = false;
  if (!j.Target) j.Enabled = true;
  // Keep the original time zone and retention policy for earlier archives.
  const original = jobs.value.find((old) => old.ID === j.ID) || freshJob();
  for (const key of ["Zone", "Missed", "Clock"] as const)
    j[key] = original[key];
  for (const key of ["Delay", "Retries", "Days", "Weeks", "Months"] as const)
    j[key] = original[key];
}
function edit(j = freshJob()) {
  step.value = j.ID ? 2 : 1;
  expanded.value = "";
  remove.value = undefined;
  copying.value = false;
  startNow.value = false;
  from.value = to.value = "";
  selected.value = [];
  confirmed.value = {};
  targets.value = {};

  draft.value = { Incremental: false, ...j };
  if (!j.ID) {
    selected.value = j.Source
      ? [j.Source]
      : props.state.Sources.length === 1
        ? [props.state.Sources[0].ID]
        : [];
    draft.value.Source = selected.value[0] || "";
  }
  window.scrollTo(0, 0);
}
watch(
  selected,
  (ids) => {
    if (draft.value && !draft.value.ID) {
      draft.value.Source = ids[0] || "";
      confirmed.value = {};
    }
  },
  { flush: "sync" },
);
if (props.seed?.ids.length) {
  const ids = props.seed.ids.filter((id) => source(id));
  const j = freshJob();
  j.Source = ids[0] || "";
  j.Name =
    ids.length === 1
      ? source(j.Source)!.DB.slice(0, 20) +
        (props.seed.sync ? " 同步" : " 备份")
      : props.seed.sync
        ? "单向同步"
        : "文件备份";
  edit(j);
  selected.value = ids;
  chooseMode(props.seed.sync);
  step.value = 2;
}
function localTime(t: string) {
  return t.slice(0, 16).replace("T", " ") + " " + t.slice(19);
}
watch(
  [draft, targets, selected, step],
  ([j], _, onCleanup) => {
    preview.value = [];
    fault.value = "";
    if (!j?.Source || incomplete.value || step.value === 1) return;
    let active = true;
    const t = setTimeout(async () => {
      try {
        const a = await (
          await props.api({
            Action: "previewJob",
            Job: {
              ...j,
              Name: j.Name || "预览",
              ...(copying.value ? { Target: targets.value[j.Source] } : {}),
            },
          })
        ).json();
        if (active) preview.value = a;
      } catch (e) {
        if (active)
          fault.value = e instanceof Error ? e.message : "时间预览失败";
      }
    }, 250);
    onCleanup(() => {
      active = false;
      clearTimeout(t);
    });
  },
  { deep: true, immediate: true },
);
const approval = ref<{ job: Job; run: boolean }>();
const approvalDialog = ref<HTMLDialogElement>();
function ask(job: Job, run: boolean) {
  approval.value = { job, run };
  approvalDialog.value?.showModal();
}
function approve() {
  const action = approval.value;
  approval.value = undefined;
  approvalDialog.value?.close();
  if (action?.run) run(action.job, true);
  else if (action) save(action.job, true);
}
async function save(j: Job, approved = false) {
  if (!j.ID && !selected.value.length) return;
  const batch = copying.value && !j.ID;
  if (batch) {
    if (incomplete.value) return;
    if (!approved) {
      confirmed.value = {};
      return ask(j, false);
    }
    if (pairs.value.some((p) => !p.Confirm)) return;
  }
  if (j.Target && j.Enabled && !approved) return ask(j, false);
  if (
    await props.act(
      "saveJob",
      {
        ID: j.ID,
        Revision: j.Revision,
        Job: j,
        ...(batch
          ? { Pairs: pairs.value }
          : !j.ID && selected.value.length > 1
            ? { IDs: selected.value }
            : {}),
        ...(!j.ID && j.Cycle !== "never" && startNow.value && j.Enabled
          ? { StartNow: true }
          : {}),
        ...(j.Target && j.Enabled ? { Confirm: source(j.Target)?.DB } : {}),
      },
      "计划已保存",
    )
  )
    draft.value = undefined;
}
async function drop(j: Job) {
  if (
    await props.act(
      "removeJob",
      { ID: j.ID, Revision: j.Revision, Confirm: j.Name },
      "计划已移除，文件已保留",
    )
  ) {
    remove.value = undefined;
    historyID.value = "";
  }
}
function destination(id: string) {
  const d = source(id);
  return d ? displayName.value(d) : "连接不可用";
}
function routeName(a: string, b: string) {
  const from = destination(a),
    to = destination(b);
  const ambiguous =
    from === to ||
    pairs.value.some(
      (p) =>
        p.Source !== a &&
        destination(p.Source) === from &&
        destination(p.Target) === to,
    );
  if (!ambiguous) return from + " → " + to;
  const left = source(a)?.DB,
    right = source(b)?.DB;
  return left === right
    ? from + " → " + to + " · " + left
    : from + " / " + left + " → " + to + " / " + right;
}
function run(j: Job, approved = false) {
  if (j.Target && !approved) return ask(j, true);
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (n) =>
    n.toString(16).padStart(2, "0"),
  ).join("");
  props.act(
    "runJob",
    {
      ID: j.ID,
      Revision: j.Revision,
      Target: id,
      ...(j.Target ? { Confirm: source(j.Target)?.DB } : {}),
    },
    "已加入执行队列，可在执行记录查看进度",
  );
}
function history(id: string) {
  historyID.value = id;
  limit.value = 10;
  props.go(11);
}
</script>
<template>
  <dialog ref="approvalDialog">
    <template v-if="approval">
      <h3>{{ approval.run ? "立即同步" : "复核同步规则" }}</h3>
      <p>写入前会保存目标库回退备份。请使用没有其他读写的专用目标库。</p>
      <p v-if="approval.job.Cycle === 'never' && !approval.run">
        保存规则不会写入目标库，手动同步时仍需确认。
      </p>
      <p :class="approval.job.EmptyOnly ? 'hint' : 'warn'">
        <b>{{ rules[rule(approval.job)].title }}</b> ·
        {{ rules[rule(approval.job)].hint }}
      </p>
      <template v-if="!approval.job.ID">
        <p>
          {{ approval.job.Incremental ? "按表增量" : "全量备份" }} ·
          {{ where(approval.job) }} ·
          {{
            approval.job.Enabled
              ? approval.job.Cycle === "never"
                ? "仅手动执行"
                : startNow
                  ? "保存后立即执行"
                  : "按计划执行"
              : "保存为暂停"
          }}
        </p>
        <label v-for="p in pairs" :key="p.Source" class="toggle sync-approval"
          ><input type="checkbox" v-model="confirmed[p.Source]" /><span>{{
            routeName(p.Source, p.Target)
          }}</span></label
        >
      </template>
      <template v-else
        ><p>
          {{ routeName(approval.job.Source, approval.job.Target!) }}
        </p>
        <p
          v-if="
            approval.job.ProtectChanges &&
            !approval.run &&
            !jobs.find((j) => j.ID === approval?.job.ID)?.Enabled
          "
        >
          重新启用将以当前目标内容为准，现有改动会在下次执行时被替换。
        </p></template
      >
      <footer>
        <button @click="approvalDialog?.close()">取消</button
        ><button
          class="primary"
          :disabled="
            busy || (!approval.job.ID && pairs.some((p) => !p.Confirm))
          "
          @click="approve"
        >
          {{ approval.job.EmptyOnly ? "确认仅写空库" : "确认覆盖" }}
        </button>
      </footer>
    </template>
  </dialog>
  <div v-if="!state.Sources.length && !showRuns" class="card empty">
    <CalendarClock class="large" />
    <h3>请先连接要备份的数据库。</h3>
    <p>连接后可手动执行或设置定时计划。</p>
    <button class="primary" @click="go(6)">添加连接</button>
  </div>
  <section v-else-if="draft && !showRuns" class="operations wizard">
    <div class="wizard-title">
      <button class="link" aria-label="返回" @click="back">
        <ChevronLeft />
      </button>
      <h1>{{ draft.ID ? "编辑计划" : "新建计划" }}</h1>
    </div>
    <form
      id="plan-editor"
      @submit.prevent="step === 1 ? advance() : save(draft)"
    >
      <div v-if="!draft.ID" class="stepper">
        <div class="row">
          <b>{{ step === 1 ? "01　选择数据" : "02　设置规则" }}</b><span
            >{{ step }} / 2</span
          >
        </div>
        <div><i :style="{ width: step * 50 + '%' }"></i></div>
      </div>
      <section v-if="step === 1" class="pick-step">
        <h2>选择要备份的数据库</h2>
        <p>勾选一个或多个 Schema，每个库单独生成计划。</p>
        <SchemaPicker
          :names="displayName"
          :sources="state.Sources"
          v-model="selected"
        />
      </section>
      <section v-else class="rules-step">
        <div v-if="!draft.ID" class="mode-switch">
          <button
            type="button"
            :aria-pressed="!copying"
            @click="chooseMode(false)"
          >
            备份到文件</button
          ><button
            type="button"
            :aria-pressed="copying"
            @click="chooseMode(true)"
          >
            同步到数据库
          </button>
        </div>
        <label class="field"
          >计划名称<input
            required
            :maxlength="draft.ID ? 120 : 32"
            v-model.trim="draft.Name"
            placeholder="例如：订单每日备份"
        /></label>
        <div v-if="draft.ID" class="field">
          <span>来源</span
          ><b
            >{{ destination(draft.Source) }} / {{ source(draft.Source)?.DB }}</b
          >
        </div>
        <div v-if="draft.Target" class="field">
          <span>目标库</span
          ><b
            >{{ destination(draft.Target) }} / {{ source(draft.Target)?.DB }}</b
          >
        </div>
        <button
          v-if="!draft.ID"
          class="field pick-again"
          type="button"
          @click="back"
        >
          <span>来源</span
          ><b>{{
            selected.length === 1
              ? destination(selected[0]) + " / " + source(selected[0])?.DB
              : "已选 " + selected.length + " 个库"
          }}</b
          ><ChevronRight />
        </button>
        <template v-if="copying">
          <details class="remap">
            <summary>调整来源与方向</summary>
            <label
              >来源实例 A<select
                v-model="from"
                @change="
                  selected = [];
                  draft.Source = '';
                  matchTargets();
                "
              >
                <option value="">全部已保存实例</option>
                <option
                  v-for="d in instances"
                  :value="instance(d)"
                  :key="instance(d)"
                >
                  {{ displayName(d) }}
                </option>
              </select></label
            >
            <button
              type="button"
              class="link"
              @click="
                switchEnds();
                draft.Source = '';
              "
            >
              ⇅ 交换来源与目标
            </button>
            <SchemaPicker
              :names="displayName"
              :sources="left"
              v-model="selected"
            />
          </details>
          <label class="field"
            >目标实例<select
              aria-label="目标实例 B"
              required
              v-model="to"
              @change="matchTargets"
            >
              <option value="">选择目标实例</option>
              <option
                v-for="d in instances"
                :value="instance(d)"
                :key="instance(d)"
              >
                {{ displayName(d) }}
              </option>
            </select></label
          >

          <p v-if="to && !right.some((d) => d.AllowOverwrite)">
            请先在数据库页添加目标库并解除其写入保护。
          </p>
          <div v-if="selected.length && to" class="mapping">
            <div
              v-for="d in left.filter((x) => selected.includes(x.ID))"
              :key="d.ID"
            >
              <template v-if="to"
                ><label class="field"
                  ><span>{{
                    selected.length > 1
                      ? displayName(d) + " / " + d.DB + " →"
                      : "目标库"
                  }}</span
                  ><select
                    required
                    v-model="targets[d.ID]"
                    @change="confirmed[d.ID] = false"
                  >
                    <option value="">请选择已保存的目标库</option>
                    <option
                      v-for="t in right"
                      :key="t.ID"
                      :value="t.ID"
                      :disabled="
                        !t.AllowOverwrite ||
                        (d.UUID === t.UUID &&
                          d.DB.toLowerCase() === t.DB.toLowerCase())
                      "
                    >
                      {{ t.DB }}{{ t.AllowOverwrite ? "" : "（写入保护）" }}
                    </option>
                  </select></label
                >
              </template>
            </div>
          </div>
          <small v-if="selected.length > 1"
            >同名库自动匹配，每对数据库生成独立计划。</small
          >
        </template>
        <label class="field"
          >保存位置<select v-model="draft.Store">
            <option v-for="l in state.Locations" :key="l.ID" :value="l.ID">
              {{ l.Name }}{{ l.Offline ? " · 离线" : "" }}
            </option>
          </select></label
        >
        <p v-if="state.UGOS && !draft.Store" class="warn">
          卸载应用会删除应用数据目录。长期备份建议使用绿联授权目录。
        </p>
        <label class="field"
          >归档方式<select v-model="draft.Incremental">
            <option :value="false">全量备份</option>
            <option :value="true">按表增量备份</option>
          </select></label
        >
        <p v-if="draft.Incremental">
          首次全量，之后根据 MySQL ROW Binlog 重新导出有变化的整张表。每 6
          次增量后刷新全量。日志或权限不足时改为全量。下载和恢复自动串联所需文件，可能包含历史数据。{{
            copying || draft.Target ? "写入目标时按整个 Schema 恢复。" : ""
          }}
        </p>
        <template v-if="copying || draft.Target">
          <label class="field"
            >写入规则<select
              :value="rule(draft)"
              @change="
                setRule(
                  draft,
                  Number(($event.target as HTMLSelectElement).value),
                )
              "
            >
              <option v-for="(r, index) in rules" :key="index" :value="index">
                {{ r.title }}
              </option>
            </select></label
          >
          <p :class="draft.EmptyOnly ? 'hint' : 'warn'">
            {{ rules[rule(draft)].hint }}
          </p>
        </template>
        <h4>定时备份</h4>
        <div class="mode-switch periods" role="group" aria-label="定时备份">
          <button
            v-for="(t, k) in periods"
            :key="k"
            type="button"
            :aria-pressed="draft.Cycle === k"
            @click="
              draft.Cycle = k;
              changeCycle(draft);
            "
          >
            {{ t }}
          </button>
        </div>
        <div v-if="draft.Cycle !== 'never'" class="pair">
          <label
            >{{ draft.Cycle === "hourly" ? "周期参考时刻" : "执行时间"
            }}<input type="time" required v-model="draft.Clock"
          /></label>
          <label v-if="draft.Cycle === 'hourly'"
            >间隔<select v-model="draft.Every">
              <option v-for="n in [1, 2, 3, 4, 6, 8, 12]" :value="n" :key="n">
                每 {{ n }} 小时
              </option>
            </select></label
          >
          <label v-if="draft.Cycle === 'weekly'"
            >执行日<select v-model="draft.Weekday">
              <option v-for="(s, i) in '日一二三四五六'" :value="i" :key="s">
                周{{ s }}
              </option>
            </select></label
          >
        </div>
        <p v-else>保存后，仅在计划列表手动执行，失败后不自动重试。</p>
        <details v-if="draft.Cycle !== 'never'">
          <summary>时区与执行预览</summary>
          <div class="pair">
            <label
              >计划时区<input
                required
                list="zones"
                v-model.trim="draft.Zone"
                placeholder="Asia/Shanghai"
              /><datalist id="zones">
                <option
                  v-for="z in [
                    'Local',
                    'Asia/Shanghai',
                    'Asia/Tokyo',
                    'UTC',
                    'America/New_York',
                    'Europe/London',
                  ]"
                  :key="z"
                >
                  {{ z }}
                </option></datalist
              ><small>Local 使用服务端时间 {{ state.Zone }}</small></label
            >
            <label
              >错过执行时间<select v-model="draft.Missed">
                <option value="latest">补最近一次</option>
                <option value="skip">跳过并提醒</option>
                <option value="quiet">等到下个周期</option>
              </select></label
            >
          </div>
          <p v-if="!draft.Enabled">计划已暂停</p>
          <p v-else v-for="(t, k) in preview" :key="t">
            {{ k + 1 }}　{{ localTime(t) }}
          </p>
        </details>
        <details>
          <summary>存储与通知</summary>
          <label class="field"
            >子目录<input
              v-model.trim="draft.Folder"
              placeholder="可选，单层目录名"
          /></label>
          <button
            type="button"
            class="link"
            :disabled="busy"
            @click="
              act(
                'probe',
                { ID: draft.Store, Folder: draft.Folder },
                '已通过位置读写检查',
              )
            "
          >
            检查存储位置
          </button>
          <label class="toggle"
            ><input
              type="checkbox"
              v-model="draft.Always"
            />每次完成都通知</label
          >
          <small>默认在最终失败、异常恢复时发出站内通知。</small>
          <label v-if="state.UGOS" class="toggle"
            ><input type="checkbox" v-model="draft.SystemNotify" />同时向绿联
            NAS 管理员发送系统通知</label
          >
          <label v-else class="toggle"
            ><input
              type="checkbox"
              v-model="draft.Notify"
              :disabled="!state.Configured && !draft.Notify"
            />同时发送到 Webhook
            {{ state.Configured ? "" : "（未配置）" }}</label
          >
        </details>
        <details v-if="draft.Cycle !== 'never'">
          <summary>
            失败重试 · {{ draft.Retries ? draft.Retries + " 次" : "不重试" }}
          </summary>
          <div class="pair">
            <label
              >最多重试次数<input
                type="number"
                min="0"
                max="5"
                required
                v-model.number="draft.Retries" /></label
            ><label
              >首次等待（分钟）<input
                type="number"
                min="1"
                max="120"
                required
                v-model.number="draft.Delay"
            /></label>
          </div>
          <small
            >只对暂时性故障重试。{{
              draft.Retries
                ? "每次分别等待 " +
                  Array.from(
                    { length: Math.min(5, draft.Retries) },
                    (_, i) => (2 * i + 1) * draft!.Delay,
                  ).join("、") +
                  " 分钟。"
                : "不重试。"
            }}</small
          >
        </details>
        <details
          v-if="draft.Cycle !== 'never'"
          :open="!!(draft.Days || draft.Weeks || draft.Months)"
        >
          <summary>
            保留建议 ·
            {{
              draft.Days || draft.Weeks || draft.Months
                ? "组合规则"
                : "全部保留"
            }}
          </summary>
          <p>每个周期保留最后一份可用备份，取并集。全部为 0 时不清理。</p>
          <div class="three">
            <label
              >近几天<input
                min="0"
                max="3650"
                type="number"
                required
                v-model.number="draft.Days" /></label
            ><label
              >近几周<input
                min="0"
                max="3650"
                type="number"
                required
                v-model.number="draft.Weeks" /></label
            ><label
              >近几个月<input
                min="0"
                max="3650"
                type="number"
                required
                v-model.number="draft.Months"
            /></label>
          </div>
          <button
            class="link"
            type="button"
            @click="Object.assign(draft, { Days: 7, Weeks: 4, Months: 12 })"
          >
            使用 7 天、4 周、12 个月
          </button>
        </details>
        <label v-if="draft.Cycle !== 'never' || !draft.Enabled" class="toggle"
          ><input type="checkbox" v-model="draft.Enabled" />启用计划</label
        >
        <label
          v-if="!draft.ID && draft.Enabled && draft.Cycle !== 'never'"
          class="toggle"
          ><input type="checkbox" v-model="startNow" />保存后立即执行一次</label
        >
        <p v-if="incomplete && to" class="bad">
          请为每个源 Schema 选择不同的可写目标。
        </p>
        <p v-else-if="fault" class="bad">{{ fault }}</p>
      </section>
      <footer>
        <button type="button" @click="draft = undefined">取消</button>
        <button
          class="primary"
          type="submit"
          :disabled="
            busy ||
            (!draft.ID && !selected.length) ||
            (step === 2 && (!!fault || incomplete))
          "
        >
          {{ step === 1 ? "下一步" : copying ? "复核并授权" : "保存计划" }}
        </button>
      </footer>
    </form>
  </section>
  <template v-else
    ><article v-if="!showRuns" class="operations plan-list">
      <div class="row plan-tools">
        <h3>
          全部计划 <span>{{ filtered.length }}</span>
        </h3>
        <label class="job-search"
          ><Search /><input
            aria-label="搜索计划或数据库"
            placeholder="搜索计划或数据库"
            type="search"
            v-model="search"
        /></label>
      </div>
      <div v-if="!filtered.length" class="empty">
        <CalendarClock class="large" />
        <p>
          {{
            jobs.length
              ? "没有匹配的计划"
              : "新建计划，选择要备份的数据库和保存位置。"
          }}
        </p>
      </div>
      <div v-else class="job-body column-label">
        <span>计划名称</span><span>备份路径</span><span>执行周期</span
        ><span>最近执行</span><span>操作</span>
      </div>
      <div v-for="j in filtered" :key="j.ID" class="job">
        <div class="job-body">
          <button
            class="job-title"
            @click="edit(j)"
            :aria-label="'编辑 ' + j.Name"
          >
            <span class="job-icon" :class="{ sync: j.Target }"
              ><component :is="j.Target ? ArrowRightLeft : Files" /></span
            ><span
              ><b>{{ j.Name }}</b
              ><small>{{ j.Target ? "单向同步" : "文件备份" }}</small></span
            >
          </button>
          <div class="path-cell">
            {{ destination(j.Source) }} →
            {{ j.Target ? destination(j.Target) : where(j)
            }}<small
              >{{ source(j.Source)?.DB
              }}{{
                j.Target && source(j.Target)?.DB !== source(j.Source)?.DB
                  ? " → " + source(j.Target)?.DB
                  : ""
              }}</small
            >
          </div>
          <div
            class="cycle-cell"
            :title="
              j.Enabled && j.Cycle !== 'never'
                ? '下次执行 ' + stamp(j.Next || '')
                : ''
            "
          >
            <span>{{ j.Enabled ? cycle(j) : "已暂停" }}</span><span>
              · {{ source(j.Source)?.DB }}</span
            >
          </div>
          <button
            class="result-cell"
            @click="history(j.ID)"
            :aria-label="'执行记录 ' + j.Name"
          >
            <span
              :class="{
                success: last(j)?.Status === '成功',
                bad: last(j)?.Status === '失败',
              }"
              ><CircleCheck v-if="last(j)?.Status === '成功'" />{{
                last(j)?.Status || "尚未执行"
              }}</span
            ><small v-if="last(j)" :title="stamp(last(j)!.Due)">{{
              shortDate(last(j)!.Due)
            }}</small>
          </button>
          <button
            class="run-now"
            :disabled="busy || (!!j.Target && !j.Enabled)"
            @click="run(j)"
          >
            {{ j.Target ? "立即同步" : "立即备份" }}
          </button>
          <button
            class="more-job"
            aria-label="更多"
            :aria-expanded="expanded === j.ID"
            @click="
              expanded = expanded === j.ID ? '' : j.ID;
              remove = undefined;
            "
          >
            <Ellipsis />
          </button>
        </div>
        <div class="job-controls job-extra" v-if="expanded === j.ID">
          <small
            >{{ j.Incremental ? "按表增量" : "全量备份"
            }}{{ j.Target ? " · " + rules[rule(j)].title : "" }} ·
            {{ destination(j.Source) }} →
            {{ j.Target ? destination(j.Target) : where(j) }} · 上次可用备份
            {{ stamp(lastGood(j)?.At || "") }}
            {{ lastGood(j) ? amount(lastGood(j)!.Bytes) : "" }}</small
          >
          <button class="link" @click="edit(j)">编辑</button>
          <button
            class="link"
            v-if="j.Cycle !== 'never' || !j.Enabled"
            :disabled="busy"
            @click="save({ ...j, Enabled: !j.Enabled })"
          >
            {{ j.Enabled ? "暂停" : "启用" }}
          </button>
          <button class="link" @click="history(j.ID)">记录</button
          ><button class="link danger" @click="remove = j">移除</button>
        </div>
        <p
          v-if="last(j) && last(j)?.Status !== '成功'"
          :class="{ bad: last(j)?.Status === '失败' }"
        >
          {{ last(j)?.Status }} · {{ last(j)?.Message }}
          {{ last(j)?.Status === "等待重试" ? stamp(last(j)!.Next) : "" }}
        </p>
        <div v-if="remove?.ID === j.ID" class="warn">
          移除计划「{{ j.Name }}」？所有备份文件将保留。
          <div class="actions">
            <button @click="remove = undefined">取消</button
            ><button class="danger" :disabled="busy" @click="drop(j)">
              确认移除
            </button>
          </div>
        </div>
      </div>
    </article>
    <article v-else class="card operations" id="runs">
      <div class="row">
        <h3>执行记录</h3>
        <select aria-label="按计划筛选" class="filter" v-model="historyID">
          <option value="">全部计划</option>
          <option v-for="j in jobs" :key="j.ID" :value="j.ID">
            {{ j.Name }}
          </option>
        </select>
      </div>
      <p v-if="!runs.length" class="empty">暂无执行记录</p>
      <details v-for="r in runs.slice(0, limit)" :key="r.ID">
        <summary>
          <Clock3 /> {{ r.Name }} · {{ r.Trigger }} · {{ r.Status }}
          <small>{{ stamp(r.Due) }}</small>
        </summary>
        <p v-for="h in r.History" :key="h">{{ h }}</p>
        <button
          v-if="['等待重试', '排队中'].includes(r.Status)"
          class="link"
          :disabled="busy"
          @click="act('cancelRun', { ID: r.ID }, '本次执行已取消')"
        >
          取消本次执行
        </button>
      </details>
      <button v-if="runs.length > limit" class="link" @click="limit += 20">
        查看更多 <ChevronRight />
      </button></article
  ></template>
</template>
