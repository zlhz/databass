<script setup lang="ts">
import SchemaPicker from "./SchemaPicker.vue";
import Plans from "./Plans.vue";
import Settings from "./Settings.vue";
import SourceLink from "./SourceLink.vue";
import { stamp, type OperationsState, type Archive } from "./operations";
import { ref, computed, onMounted, onUnmounted, watch } from "vue";
import {
  Settings as SettingsIcon,
  ArrowLeftRight,
  LayoutGrid,
  Database,
  CalendarClock,
  Plus,
  CheckCircle2,
  HardDriveDownload,
  ShieldCheck,
  LockKeyhole,
  Download,
  ArrowUpRight,
  Clock3,
  ArchiveRestore,
  Shield,
  ShieldOff,
  ChevronRight,
} from "lucide-vue-next";
type Source = {
  ID: string;
  Name: string;
  DB: string;
  Host: string;
  Port: number;
  AllowOverwrite: boolean;
  UUID: string;
  User: string;
  TLS: string;
  CA: string;
  Password: string;
};
type FileInfo = Archive & {
  ID: string;
  At: string;
  Name: string;
  DB: string;
  Kind: string;
  Hash: string;
  Source: string;
  UUID: string;
  Unavailable?: boolean;
  Bytes: number;
  Tables: number;
};
type State = Omit<OperationsState, "Sources" | "Files"> & {
  Version?: string;
  Sources: Source[];
  Files: FileInfo[];
  Logs: { At: string; Message: string; OK: boolean }[];
  Clock: string;
  Plan: string;
  Ready: boolean;
  Busy: boolean;
  Zone: string;
  Last: string;
};
const pages = [
  {
    title: "概览",
    hint: "查看数据库连接、备份记录和计划。",
  },
  {
    title: "数据库",
    hint: "MySQL 中，一个 Schema 对应一个数据库。选择需要备份或同步的 Schema。",
  },
  {
    title: "备份记录",
    hint: "下载备份文件，或选择一个时间点恢复数据。",
  },
  {
    title: "恢复备份",
    hint: "选择一份备份，恢复到另一个数据库。回退备份仅限原连接使用。",
  },
  {
    title: "备份与同步",
    hint: "手动或定时备份到文件，也可单向同步到另一个数据库。",
  },
  {
    title: "操作日志",
    hint: "显示最近 200 次操作及执行结果。",
  },
  {
    title: "添加连接",
    hint: "连接 MySQL 实例，勾选需要管理的数据库。",
  },
  {
    title: "存储位置",
    hint: "管理备份目录与可用空间。切换位置不会移动已有文件。",
  },
  { title: "结果通知", hint: "查看站内事件和外部通知的投递结果。" },
  {
    title: "清理建议",
    hint: "保留规则只提供建议。勾选后需再次确认，不会自动删除。",
  },
  {
    title: "回收站",
    hint: "还原至原位置，或确认永久删除。回收站不会自动清空。",
  },
  {
    title: "执行记录",
    hint: "查看各计划的执行时间、结果和失败原因。",
  },
];
const navigation = [
  { id: 0, label: "概览", icon: LayoutGrid, children: [] },
  { id: 1, label: "数据库", icon: Database, children: [] },
  { id: 4, label: "备份与同步", icon: ArrowLeftRight, children: [4, 2, 3, 11] },
  { id: 7, label: "设置", icon: SettingsIcon, children: [7, 8, 5] },
];
const plans = ref<InstanceType<typeof Plans>>();
const section = computed(() =>
  navigation.find(
    (n) =>
      n.id === page.value ||
      n.children.includes(page.value) ||
      (page.value === 6 && n.id === 1) ||
      ([9, 10].includes(page.value) && n.id === 4),
  )!,
);

const blank = (): Source => ({
  ID: "",
  Name: "",
  DB: "",
  Host: "",
  Port: 3306,
  AllowOverwrite: false,
  UUID: "",
  User: "",
  Password: "",
  CA: "",
  TLS: "VERIFY_IDENTITY",
});
const native = import.meta.env.MODE === "ugos";
const consentKey = "com.zlhz.databass.privacy.20261230.v4";
const needsConsent = ref(native);
function acceptPolicy() {
  try {
    localStorage.setItem(consentKey, "accepted");
  } catch {
    /* 会话内有效 */
  }
  needsConsent.value = false;
  login();
}
const signingIn = ref(false);
const loginInfo = ref<{ setup: boolean; local: boolean; legacy: boolean }>();
const password = ref(""),
  repeated = ref(""),
  oldKey = ref("");
const token = ref(native ? "" : sessionStorage.getItem("databass") || ""),
  state = ref<State>(),
  page = ref(0),
  busy = ref(false),
  message = ref(""),
  error = ref(false),
  form = ref(blank()),
  moreSchema = ref(""),
  checked = ref<string[]>([]),
  filterID = ref(""),
  access = ref<HTMLDialogElement>(),
  accessId = ref(""),
  accessConfirm = ref(""),
  fileId = ref(""),
  targetId = ref(""),
  confirm = ref(""),
  deleting = ref<Source>(),
  removeText = ref(""),
  jobFilter = ref(""),
  fileLimit = ref(30),
  modal = ref<HTMLDialogElement>(),
  timer = ref(0);
const sources = computed(() => state.value?.Sources || []);
const targets = computed(() => sources.value.filter((x) => x.AllowOverwrite));
const files = computed(() =>
  (state.value?.Files || []).filter((f) => !f.Trash),
);
const available = computed(() => files.value.filter((f) => !f.Unavailable));
const records = computed(() =>
  page.value === 0
    ? files.value.slice(0, 3)
    : files.value
        .filter(
          (f) =>
            (!filterID.value || f.Source === filterID.value) &&
            (!jobFilter.value || f.JobID === jobFilter.value),
        )
        .slice(0, fileLimit.value),
);
const picked = computed(() => files.value.find((f) => f.ID === fileId.value));

const target = computed(() =>
  sources.value.find((x) => x.ID === targetId.value),
);
const editing = computed(() =>
  sources.value.find((x) => x.ID === accessId.value),
);

const originConnection = computed(() =>
  sources.value.find((d) => d.ID === picked.value?.Source),
);
const rollback = computed(() => picked.value?.Kind === "回退");
const manualCount = computed(
  () =>
    state.value?.Jobs.filter((j) => j.Enabled && j.Cycle === "never").length ||
    0,
);
const activeJobs = computed(() =>
  (state.value?.Jobs || [])
    .filter((j) => j.Enabled && j.Cycle !== "never")
    .sort((a, b) => String(a.Next).localeCompare(String(b.Next))),
);
const attention = computed(() =>
  (state.value?.Jobs || [])
    .map((j) => state.value?.Runs.find((r) => r.JobID === j.ID))
    .filter(
      (r) => r && ["失败", "等待重试", "排队中", "执行中"].includes(r.Status),
    ),
);
async function removeConnection() {
  const d = deleting.value;
  if (!d || d.DB !== removeText.value) return;
  deleting.value = undefined;
  await act(
    "remove",
    { ID: d.ID, Confirm: removeText.value },
    "连接已移除，已有文件保留",
  );
}
function sameDatabase(d: Source) {
  const origin = picked.value;
  if (!origin || rollback.value) return false;
  return (
    !!origin.UUID &&
    origin.UUID === d.UUID &&
    origin.DB.toLowerCase() === d.DB.toLowerCase()
  );
}
const canWrite = computed(() => {
  const dest = target.value;
  if (
    !dest?.AllowOverwrite ||
    !picked.value ||
    sameDatabase(dest) ||
    busy.value ||
    state.value?.Busy
  )
    return false;
  if (
    picked.value.Unavailable ||
    (rollback.value && picked.value.Source !== dest.ID)
  )
    return false;
  return confirm.value === dest.DB;
});
function label(d: Source) {
  return d.Name + " · " + d.User + "@" + d.Host + ":" + d.Port + " / " + d.DB;
}
function protect(d: Source) {
  accessId.value = d.ID;
  accessConfirm.value = "";
  access.value?.showModal();
}
function backup(id?: string) {
  if (busy.value || state.value?.Busy) return;
  manualIDs.value = id
    ? [id]
    : checked.value.length
      ? [...checked.value]
      : sources.value.length === 1
        ? [sources.value[0].ID]
        : [];
  showPicker.value = true;
  modal.value?.showModal();
}
const size = (n: number) =>
  n >= 1048576 ? (n / 1048576).toFixed(1) + " MB" : Math.ceil(n / 1024) + " KB";
const date = (s: string) =>
  new Date(s).toLocaleString("zh-CN", { hour12: false });
const days = computed(() =>
  Array.from({ length: 7 }, (_, i) => {
    const d = new Date();
    d.setDate(d.getDate() + i - 6);
    return {
      label: d.getMonth() + 1 + "/" + d.getDate(),
      n: files.value
        .filter(
          (f) =>
            f.Kind !== "回退" &&
            new Date(f.At).toDateString() === d.toDateString(),
        )
        .reduce((a, f) => a + f.Bytes, 0),
    };
  }),
);
const peak = computed(() => Math.max(1, ...days.value.map((x) => x.n)));
let session = 0,
  refreshId = 0;
function logout() {
  if (!native && token.value) {
    void fetch("/auth", {
      method: "DELETE",
      redirect: "error",
      headers: { Authorization: "Bearer " + token.value },
    }).catch(() => {});
  }
  session++;
  refreshId++;
  if (!native) sessionStorage.removeItem("databass");
  state.value = undefined;
  token.value = "";
  manualIDs.value = [];
  fileId.value = "";
  targetId.value = "";
  accessId.value = accessConfirm.value = filterID.value = "";
  deleting.value = undefined;
  removeText.value = "";
  form.value = blank();
  busy.value = false;
  go(0);
}
function selectBackup(id: string) {
  confirm.value = "";
  fileId.value = id;
  targetId.value = picked.value?.Kind === "回退" ? picked.value.Source : "";
}

function note(m = "", e = false) {
  message.value = m;
  error.value = e;
}
const planSeed = ref<{ ids: string[]; sync: boolean }>();
const searchSchema = ref("");
const groups = computed(() => {
  const matches = new Map<string, Source[]>();
  const q = searchSchema.value.trim().toLowerCase();
  for (const d of sources.value) {
    if (q && !label(d).toLowerCase().includes(q)) continue;
    const k = JSON.stringify([d.UUID, d.Host, d.Port, d.User]);
    const group = matches.get(k) || [];
    group.push(d);
    matches.set(k, group);
  }
  return Array.from(matches, ([key, rows]) => ({ key, rows, first: rows[0] }));
});
function planFor(d: Source | null, sync: boolean) {
  const ids = d ? [d.ID] : [...checked.value];
  go(4);
  planSeed.value = { ids, sync };
}
function toggleGroup(rows: Source[]) {
  const ids = new Set(checked.value);
  const all = rows.every((d) => ids.has(d.ID));
  for (const d of rows)
    if (all) ids.delete(d.ID);
    else ids.add(d.ID);
  checked.value = [...ids];
}
const extra = ref<Source>();
const extraDialog = ref<HTMLDialogElement>();
const extraNames = ref<string[]>([]);
const extraIDs = ref<string[]>([]);
function stored(db: string) {
  const x = extra.value;
  return (
    !!x &&
    sources.value.some(
      (d) =>
        d.UUID === x.UUID &&
        d.Host === x.Host &&
        d.Port === x.Port &&
        d.User === x.User &&
        d.DB === db,
    )
  );
}
async function expand(d: Source) {
  if (busy.value) return;
  busy.value = true;
  note();
  const current = session;
  try {
    const found = await (await api({ Action: "discover", ID: d.ID })).json();
    if (current !== session || page.value !== 1) return;
    extra.value = d;
    extraNames.value = found.Databases;
    extraIDs.value = [];
    extraDialog.value?.showModal();
  } catch (e) {
    if (current === session)
      note(e instanceof Error ? e.message : "读取 Schema 失败", true);
  } finally {
    if (current === session) busy.value = false;
  }
}
async function addExtra() {
  const d = extra.value;
  if (!d || !extraIDs.value.length) return;
  extraDialog.value?.close();
  if (
    await act(
      "addDatabases",
      { ID: d.ID, Source: { UUID: d.UUID }, IDs: extraIDs.value },
      "已添加所选 Schema，默认开启写入保护",
    )
  )
    searchSchema.value = "";
}
function go(i: number) {
  planSeed.value = undefined;
  if (i !== 1) {
    searchSchema.value = "";
    checked.value = [];
    extra.value = undefined;
    extraDialog.value?.close();
  }

  if (page.value === 6 && i !== 6) form.value = blank();
  if (i !== 1 && i !== 6) selectBackup("");
  if (i === 2) filterID.value = "";
  page.value = i;
  window.scrollTo(0, 0);
  confirm.value = "";
  note();
  if (i === 2) {
    jobFilter.value = "";
    fileLimit.value = 30;
  }
  deleting.value = undefined;
  removeText.value = "";
}
function restore(id: string) {
  go(3);
  selectBackup(id);
}
function transfer() {
  if (!canWrite.value) return;
  const request = {
    ID: fileId.value,
    Target: targetId.value,
    Confirm: confirm.value,
  };
  confirm.value = "";
  act("restore", request, "恢复完成，已核对目标数据库的表数量");
}
async function api(body?: unknown, suffix = "") {
  const current = session;
  let headers: Record<string, string>;
  if (native) {
    try {
      headers = await (await import("./ugos")).gatewayHeaders();
    } catch {
      const reason = "无法验证绿联登录，请从绿联桌面重新打开数据酷。";
      if (current === session) {
        logout();
        note(reason, true);
      }
      throw Error(reason);
    }
  } else headers = { Authorization: "Bearer " + token.value };
  if (current !== session) throw Error("会话已结束");
  const r = await fetch((native ? "/api/v1/workspace" : "/api") + suffix, {
    method: body ? "POST" : "GET",
    redirect: "error",
    headers: { ...headers, "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!r.ok) {
    if (r.status === 401 || (native && r.status === 403)) {
      const reason = native
        ? r.status === 403
          ? "仅绿联 NAS 管理员可进入数据酷。"
          : "请重新登录绿联桌面。"
        : "会话已失效，请重新登录";
      if (current === session) {
        logout();
        note(reason, true);
      }
      throw Error(reason);
    }
    throw Error((await r.text()).trim());
  }
  return r;
}
async function load() {
  const id = ++refreshId;
  const key = token.value;
  const d: State = await (await api()).json();
  if (id !== refreshId || key !== token.value) return;
  d.Files ??= [];
  d.Logs ??= [];
  d.Sources ??= [];
  d.Jobs ??= [];
  d.Runs ??= [];
  d.Locations ??= [];
  d.Notices ??= [];
  d.Roots ??= [];
  d.Cleanup ??= { Batch: "", Eligible: [], Protected: {} };

  state.value = d;
  checked.value = checked.value.filter((id) =>
    d.Sources.some((x) => x.ID === id),
  );
  if (!native) sessionStorage.setItem("databass", token.value);
}
async function changeProtection() {
  const d = editing.value;
  if (!d || (!d.AllowOverwrite && accessConfirm.value !== d.DB)) return;
  access.value?.close();
  await act(
    d.AllowOverwrite ? "protect" : "unprotect",
    { ID: d.ID, Confirm: accessConfirm.value },
    d.AllowOverwrite
      ? "已开启写入保护"
      : "已解除写入保护。恢复前仍须确认目标库名。",
  );
}
async function readLogin() {
  const r = await fetch("/auth", { cache: "no-store", redirect: "error" });
  if (!r.ok) throw Error("无法获取登录状态，请重试");
  loginInfo.value = await r.json();
  if (loginInfo.value?.setup) {
    token.value = "";
    sessionStorage.removeItem("databass");
  }
}
async function login() {
  if (needsConsent.value) return;
  if (signingIn.value) return;
  signingIn.value = true;
  try {
    note();
    if (!native) {
      if (
        !loginInfo.value ||
        (loginInfo.value.setup && !loginInfo.value.local)
      ) {
        await readLogin();
        if (!token.value) return;
      }
      if (!token.value && loginInfo.value) {
        const setup = loginInfo.value.setup;
        if (setup && password.value !== repeated.value)
          throw Error("两次输入的密码不一致");
        const r = await fetch("/auth", {
          method: "POST",
          redirect: "error",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            setup,
            password: password.value,
            legacy: oldKey.value,
          }),
        });
        if (!r.ok) {
          if (r.status === 409) {
            password.value = repeated.value = oldKey.value = "";
            await readLogin();
          }
          throw Error((await r.text()).trim());
        }
        token.value = (await r.json()).token;
        password.value = repeated.value = oldKey.value = "";
        loginInfo.value.setup = loginInfo.value.legacy = false;
      }
    }
    await load();
  } catch (e) {
    note(e instanceof Error ? e.message : String(e), true);
  } finally {
    signingIn.value = false;
  }
}
const catalog = ref<{ UUID: string; Databases: string[] }>();
const selectedDBs = ref<string[]>([]);
const manualIDs = ref<string[]>([]);
const showPicker = ref(false);
let discovery = 0;
watch(
  () => [
    form.value,
    form.value.Host,
    form.value.Port,
    form.value.User,
    form.value.Password,
    form.value.TLS,
    form.value.CA,
  ],
  () => {
    discovery++;
    catalog.value = undefined;
    selectedDBs.value = [];
  },
  { flush: "sync" },
);
function savedDB(db: string) {
  return sources.value.some(
    (d) =>
      d.UUID === catalog.value?.UUID &&
      d.Host === form.value.Host &&
      d.Port === form.value.Port &&
      d.User === form.value.User &&
      d.DB === db,
  );
}
async function discover() {
  if (busy.value || !parseHost()) return;
  const ticket = ++discovery;
  busy.value = true;
  note();
  try {
    const c = await (
      await api({ Action: "discover", Source: form.value })
    ).json();
    if (ticket !== discovery) return;
    catalog.value = c;
    selectedDBs.value = c.Databases.filter(
      (db: string) => db === form.value.DB && !savedDB(db),
    );
    if (!c.Databases.length)
      note("已连接，但未找到可见的业务库。请检查账号权限和库名。", true);
  } catch (e) {
    if (ticket === discovery)
      note(e instanceof Error ? e.message : String(e), true);
  } finally {
    busy.value = false;
  }
}
function saveConnection() {
  if (form.value.ID)
    return act(
      "edit",
      { ID: form.value.ID, Source: form.value },
      "已验证并保存连接",
    );
  if (catalog.value)
    return act(
      "addDatabases",
      {
        IDs: selectedDBs.value,
        Source: { ...form.value, UUID: catalog.value.UUID },
      },
      "已保存所选数据库",
    );
  return discover();
}
function parseHost() {
  const d = form.value;
  if (!/^(?:(?:jdbc:)?mysql:\/\/|[^:/?#]+:\d+$|\[)/i.test(d.Host)) {
    if (!/[/?#@]/.test(d.Host)) return true;
    note("主机地址请只填域名或 IP，也可粘贴单主机 MySQL 连接串。", true);
    return false;
  }
  const parts =
    /^(?:(?:jdbc:)?mysql:\/\/)?(\[[a-f0-9:]+\]|[a-z0-9][a-z0-9.-]*)(?::(\d{1,5}))?(?:\/([a-z0-9_]{0,64}))?(?:\?[^#]*)?$/i.exec(
      d.Host,
    );
  if (!parts || (parts[2] && (+parts[2] < 1 || +parts[2] > 65535))) {
    note(
      "请检查主机和端口，连接串仅支持单个主机，用户名和密码请单独填写。",
      true,
    );
    return false;
  }
  if (parts[3] && d.DB && d.DB !== parts[3]) {
    note("连接串与当前数据库名不一致。请核对库名，或只填写主机域名。", true);
    return false;
  }
  d.Host = parts[1].replace(/^\[|\]$/g, "");
  if (parts[2]) d.Port = Number(parts[2]);
  if (parts[3] && !d.ID) d.DB = parts[3];
  note("已拆分主机地址。连接参数已忽略，请核对端口、库名和 TLS 设置。");
  return true;
}
async function act(Action: string, extra = {}, success = "操作成功") {
  if (busy.value) return;
  if (["test", "add", "edit", "addDatabases"].includes(Action) && !parseHost())
    return;
  const current = session;
  refreshId++;
  busy.value = true;
  window.scrollTo(0, 0);
  note();
  try {
    await api({ Action, ...extra });
    if (current !== session) return;
    if (
      (Action === "add" || Action === "edit" || Action === "addDatabases") &&
      page.value === 6
    ) {
      form.value = blank();
      go(1);
    }
    if (Action === "restore" && page.value === 3) {
      confirm.value = "";
      go(2);
    }
    modal.value?.close();
    note(success);
    return true;
  } catch (e) {
    if (current === session) {
      if (Action === "restore") confirm.value = "";
      note(e instanceof Error ? e.message : String(e), true);
    }
  } finally {
    if (current === session) {
      busy.value = false;
      await load().catch(() => {
        if (current === session) note("无法读取状态，请重新连接", true);
      });
    }
  }
}
async function download(f: FileInfo) {
  try {
    const name = f.DB + "-" + f.ID + ".sql.gz";
    const picker = window as Window & {
      showSaveFilePicker?: (opts: { suggestedName: string }) => Promise<{
        createWritable: () => Promise<WritableStream<Uint8Array>>;
      }>;
    };
    note();
    let handle;
    if (!native && window.self === window.top && picker.showSaveFilePicker) {
      try {
        handle = await picker.showSaveFilePicker({ suggestedName: name });
      } catch (e) {
        if (!(
          e instanceof DOMException &&
          ["SecurityError", "NotAllowedError"].includes(e.name)
        ))
          throw e;
      }
    }
    const r = await api(undefined, "?download=" + f.ID);
    if (handle && r.body) {
      await r.body.pipeTo(await handle.createWritable());
      note("备份已保存");
      return;
    }
    const url = URL.createObjectURL(await r.blob());
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    note("已请求下载，请在浏览器或客户端的下载列表中查看。");
    setTimeout(() => URL.revokeObjectURL(url), 30000);
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") return;
    note(e instanceof Error ? e.message : String(e), true);
  }
}
async function ca(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0];
  const owner = form.value;
  owner.CA = "";
  if (f && f.size < 800000) {
    const data = await f.text();
    if (
      (e.target as HTMLInputElement).files?.[0] === f &&
      owner.TLS === "VERIFY_IDENTITY"
    )
      owner.CA = data;
  } else note("请选择小于 800 KB 的证书", true);
}
onMounted(() => {
  if (native) {
    try {
      needsConsent.value = localStorage.getItem(consentKey) !== "accepted";
    } catch {
      /* 禁用存储时每次询问 */
    }
  }
  if (!needsConsent.value) login();
  timer.value = window.setInterval(() => {
    if (state.value && !busy.value)
      load().catch(() => {
        if (state.value) note("服务连接中断", true);
      });
  }, 5000);
});
onUnmounted(() => clearInterval(timer.value));
</script>
<template>
  <form class="login card" v-if="!state" @submit.prevent="login">
    <h1 class="brand">
      <img class="logo" src="/app-icon.svg" alt="" />
      <span>数据酷<span lang="en">databass</span></span>
    </h1>
    <template v-if="needsConsent">
      <h2>使用前请阅读隐私政策</h2>
      <p>
        数据酷通过绿联验证管理员身份，使用你提供的数据库凭据执行任务。备份含原始数据，保存在
        NAS 上，归档文件本身未加密。
      </p>
      <p>
        请阅读<a href="./privacy.html" target="_blank" rel="noopener noreferrer"
          >《隐私政策》</a
        >。如不同意，请关闭应用窗口。
      </p>
      <button type="button" class="primary" @click="acceptPolicy">
        同意并继续
      </button>
    </template>
    <template v-else-if="native">
      <p>
        {{
          signingIn ? "正在验证绿联账号…" : "请使用绿联 NAS 管理员账号进入。"
        }}
      </p>
      <button class="primary" :disabled="signingIn">使用绿联账号进入</button>
    </template>
    <template v-else-if="!loginInfo">
      <p v-if="signingIn">正在检查登录状态…</p>
      <button v-else class="primary">重试</button>
    </template>
    <template v-else-if="loginInfo.setup && !loginInfo.local">
      <p>
        请先在运行数据酷的设备上打开 http://127.0.0.1:18736
        设置管理员密码。设置完成后，返回此处登录。
      </p>
      <button class="primary" :disabled="signingIn">刷新登录状态</button>
    </template>
    <template v-else>
      <p>
        {{
          loginInfo.setup
            ? "首次使用，请设置至少 12 个字符的管理员密码。"
            : "请输入管理员密码。"
        }}
      </p>
      <template v-if="loginInfo.legacy">
        <p>
          检测到旧版配置。请从数据目录的 access.key 复制原密钥，仅需验证一次。
        </p>
        <input
          required
          type="password"
          placeholder="旧版访问密钥"
          v-model.trim="oldKey"
          autocomplete="off"
        />
      </template>
      <input
        required
        type="password"
        placeholder="管理员密码"
        v-model="password"
        :autocomplete="loginInfo.setup ? 'new-password' : 'current-password'"
      />
      <input
        v-if="loginInfo.setup"
        required
        type="password"
        placeholder="再次输入密码"
        v-model="repeated"
        autocomplete="new-password"
      />
      <button class="primary" :disabled="signingIn">
        {{ loginInfo.setup ? "设置密码并进入" : "进入工作空间" }}
      </button>
    </template>
    <p v-if="message" class="bad" role="alert">{{ message }}</p>
    <div class="license-note"><SourceLink /> · MIT 许可证</div>
  </form>
  <div
    v-else
    class="shell"
    :class="{ editingPlan: page === 4 && plans?.draft }"
    :data-page="page"
  >
    <aside>
      <strong class="brand">
        <img class="logo" src="/app-icon.svg" alt="" />
        <span>数据酷<span lang="en">databass</span></span>
      </strong>
      <small
        >{{ native ? "绿联 NAS · 管理员" : "工作空间"
        }}{{ state.Version ? " · v" + state.Version : "" }}</small
      >
      <nav class="main-nav" aria-label="主导航">
        <button
          v-for="item in navigation"
          :key="item.id"
          :class="{ active: section.id === item.id }"
          :aria-current="section.id === item.id ? 'page' : undefined"
          @click="go(item.id)"
        >
          <component :is="item.icon" />{{ item.label }}
        </button>
      </nav>
      <SourceLink />
      <a
        v-if="native"
        class="policy-link"
        href="./privacy.html"
        target="_blank"
        rel="noopener noreferrer"
        >隐私政策</a
      >
      <button
        :aria-label="native ? '离开工作空间' : '退出工作空间'"
        class="logout"
        @click="logout"
      >
        <LockKeyhole /><span>{{
          native ? "离开工作空间" : "退出工作空间"
        }}</span>
      </button>
    </aside>
    <main>
      <header v-if="page !== 4 || !plans?.draft">
        <div>
          <h1>
            {{
              page === 6 && form.ID
                ? "编辑连接"
                : section.children.length
                  ? section.label
                  : pages[page].title
            }}
          </h1>
          <p v-if="[3, 6, 9, 10].includes(page)">{{ pages[page].hint }}</p>
        </div>
        <button
          v-if="page === 0 || page === 2"
          class="primary"
          :disabled="busy || state.Busy"
          @click="sources.length ? backup() : go(6)"
        >
          <component :is="sources.length ? HardDriveDownload : Plus" />{{
            sources.length ? "立即备份" : "添加连接"
          }}
        </button>
        <button v-if="page === 1" class="primary" @click="go(6)">
          <Plus />添加连接
        </button>
        <button
          v-if="page === 4 && sources.length && !plans?.draft"
          class="primary new-plan"
          aria-label="新建计划"
          @click="plans?.edit()"
        >
          <Plus /><span>新建计划</span>
        </button>
      </header>
      <nav
        v-if="section.children.length && !(page === 4 && plans?.draft)"
        class="plan-tabs section-tabs"
        :aria-label="section.label + '栏目'"
      >
        <button
          v-for="id in section.children"
          :key="id"
          :aria-pressed="page === id || (id === 2 && [9, 10].includes(page))"
          @click="go(id)"
        >
          {{ id === 4 ? "计划" : pages[id].title }}
        </button>
      </nav>
      <p class="notice" v-if="!state.Ready">
        {{
          native
            ? "内置 MySQL 客户端启动失败，请检查安装包与系统运行库。"
            : "未检测到完整的 MySQL 8 客户端。请将 mysql 和 mysqldump 加入服务 PATH。"
        }}
      </p>
      <p v-if="busy || state.Busy" class="notice" role="status">
        正在执行任务，请等待完成…
      </p>
      <p v-if="message" role="status" :class="['notice', { bad: error }]">
        {{ message }}
      </p>
      <template v-if="page === 0">
        <p v-for="p in state.Problems" :key="p.ID" class="warn">
          {{ p.Name }} · {{ p.Reason }}
        </p>
        <section v-if="available.length" class="latest-backup row wrap">
          <div>
            <b><ShieldCheck /> 最近可用备份</b>
            <h2>{{ stamp(available[0].At) }}</h2>
          </div>
          <button @click="go(2)">查看记录</button>
        </section>
        <section class="stats">
          <article class="card">
            <Database class="statIcon" /><span>数据库连接</span>
            <h2>{{ sources.length }} 个</h2>
            <small>{{
              sources.length
                ? "允许覆盖 " + targets.length + " 个"
                : "添加连接后即可备份"
            }}</small>
          </article>
          <article class="card">
            <HardDriveDownload class="statIcon" /><span>可用备份</span>
            <h2>{{ available.length }} 份</h2>
            <small>{{
              available.length
                ? "合计 " +
                  size(available.reduce((sum, f) => sum + f.Bytes, 0)) +
                  (available.some((f) => f.Kind === "回退")
                    ? " · 含回退备份"
                    : "")
                : "尚无可用文件"
            }}</small>
          </article>
          <article class="card">
            <Clock3 class="statIcon" /><span>备份与同步</span>
            <h2>
              {{
                activeJobs.length
                  ? activeJobs.length + " 个定时"
                  : manualCount
                    ? manualCount + " 个手动"
                    : "未启用"
              }}
            </h2>
            <small>{{
              activeJobs.length
                ? "下次 " +
                  stamp(activeJobs[0].Next || "") +
                  " · " +
                  activeJobs[0].Name
                : manualCount
                  ? "在计划列表手动执行"
                  : "可设置手动或定时执行"
            }}</small>
          </article>
        </section>
        <div class="notice row wrap" v-if="attention.length">
          <span
            >{{ attention[0]?.Name }} · {{ attention[0]?.Status }}
            {{ attention[0]?.Message }}
            {{
              attention[0]?.Status === "等待重试"
                ? " · " + stamp(attention[0].Next)
                : ""
            }}</span
          ><button @click="go(11)">查看执行记录</button>
        </div>
        <div
          class="row wrap stack"
          v-if="state.Jobs.length || state.Locations.length > 1"
        >
          <button class="link" @click="go(7)">
            存储位置 · {{ state.Locations.length }} 个</button
          ><button
            v-if="state.Cleanup.Eligible.length"
            class="link"
            @click="go(9)"
          >
            查看清理建议 · {{ state.Cleanup.Eligible.length }} 份
          </button>
          <button class="link" v-if="state.Notices.length" @click="go(8)">
            最近通知 · {{ state.Notices[0].Message }}
          </button>
        </div>
        <section class="grid">
          <article v-if="!files.length" class="card first-run">
            <h3>首次备份</h3>
            <ol>
              <li :class="{ done: sources.length }">
                <b>连接数据库</b
                ><small
                  >填写地址、库名和账号。只做备份时建议使用只读账号。</small
                >
              </li>
              <li>
                <b>立即备份</b
                ><small>选择一个连接，备份文件会保存到应用数据目录。</small>
              </li>
              <li>
                <b>查看备份记录</b
                ><small>核对备份时间和大小，按需下载文件或恢复数据。</small>
              </li>
            </ol>
          </article>
          <article v-else class="card">
            <div class="row">
              <h3>每日备份大小</h3>
              <small>近 7 天 · 不含回退备份</small>
            </div>
            <div class="chart">
              <div v-for="day in days" :key="day.label">
                <small>{{ day.n ? size(day.n) : "—" }}</small><b
                  :style="{ height: Math.max(2, (day.n / peak) * 100) + 'px' }"
                ></b
                ><small>{{ day.label }}</small>
              </div>
            </div>
          </article>
          <article class="card shortcuts">
            <h3>快捷操作</h3>
            <button
              :disabled="busy || state.Busy"
              @click="sources.length ? backup() : go(6)"
            >
              <component
                :is="sources.length ? HardDriveDownload : Database"
              /><span
                >{{ sources.length ? "备份数据库" : "连接 MySQL"
                }}<small>{{
                  sources.length
                    ? "保存当前数据，生成备份文件"
                    : "填写已有数据库的连接信息"
                }}</small></span
              ><ChevronRight />
            </button>
            <button @click="go(4)">
              <CalendarClock /><span
                >备份与同步<small>管理备份计划、执行记录和重试</small></span
              ><ChevronRight />
            </button>
            <button @click="go(3)">
              <ArchiveRestore /><span
                >从备份恢复<small>选择历史文件，还原到指定数据库</small></span
              ><ChevronRight />
            </button>
          </article>
        </section>
      </template>
      <article v-if="page === 0 || page === 2" class="card table">
        <div class="row">
          <h3>{{ page ? "备份文件" : "最近备份" }}</h3>
          <select
            v-if="page && sources.length"
            v-model="filterID"
            class="filter"
            aria-label="按数据库筛选"
          >
            <option value="">全部数据库</option>
            <option v-for="d in sources" :key="d.ID" :value="d.ID">
              {{ label(d) }}
            </option>
          </select>
          <button class="link" v-if="!page" @click="go(2)">
            全部记录 <ArrowUpRight />
          </button>
        </div>
        <div v-if="page === 2" class="row wrap">
          <select
            v-if="state.Jobs.length"
            v-model="jobFilter"
            class="filter"
            aria-label="按计划筛选"
          >
            <option value="">全部计划</option>
            <option v-for="j in state.Jobs" :key="j.ID" :value="j.ID">
              {{ j.Name }}
            </option>
          </select>
          <div class="actions">
            <button class="link" @click="go(9)">
              清理建议 · {{ state.Cleanup.Eligible.length }}</button
            ><button class="link" @click="go(10)">回收站</button>
          </div>
        </div>
        <table v-if="records.length">
          <thead>
            <tr>
              <th>备份时间</th>
              <th>数据库</th>
              <th>大小</th>
              <th>类型</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="f in records" :key="f.ID">
              <td>{{ date(f.At) }}</td>
              <td>
                {{ f.Name
                }}<small
                  >{{ f.DB }} ·
                  {{
                    state.Locations.find((l) => l.ID === f.Store)?.Name ||
                    "应用数据目录"
                  }}{{ f.Folder ? "/" + f.Folder : "" }}</small
                >
              </td>
              <td>{{ size(f.Bytes) }}</td>
              <td>
                {{ f.Kind === "回退" ? "回退备份" : f.Kind
                }}<small v-if="f.Strategy">{{ f.Strategy }}</small>
              </td>
              <td>
                <em :class="{ bad: f.Unavailable }" :title="f.Hash">{{
                  f.Unavailable ? f.Issue || "文件异常" : "归档已校验"
                }}</em>
              </td>
              <td>
                <button
                  class="link"
                  :disabled="f.Unavailable || state.Busy || busy"
                  @click="restore(f.ID)"
                >
                  恢复</button
                ><button
                  class="link"
                  :disabled="f.Unavailable"
                  @click="download(f)"
                >
                  <Download />下载</button
                ><button
                  v-if="page === 2"
                  class="link"
                  :disabled="busy || state.Busy || f.Trash"
                  @click="
                    act(
                      'pin',
                      { ID: f.ID },
                      f.Pinned ? '已取消重要标记' : '已标记为重要',
                    )
                  "
                >
                  {{ f.Pinned ? "取消重要" : "标记重要" }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-else class="empty">
          {{ filterID ? "此连接暂无备份记录" : "暂无备份记录" }}
        </p>
        <button
          v-if="page === 2 && records.length === fileLimit"
          class="link"
          @click="fileLimit += 30"
        >
          查看更多
        </button>
      </article>
      <article class="card" v-if="page === 1">
        <div class="warn" v-if="deleting">
          <b>移除连接 · {{ label(deleting) }}</b>
          <p>不会删除已有备份。</p>
          <label
            >输入库名 {{ deleting.DB }} 确认移除<input v-model="removeText"
          /></label>
          <div class="actions">
            <button @click="deleting = undefined">取消</button
            ><button
              class="danger"
              :disabled="busy || removeText !== deleting.DB"
              @click="removeConnection"
            >
              确认移除
            </button>
          </div>
        </div>
        <div class="next-step" v-if="picked && !picked.Unavailable">
          <span
            >{{ picked.Name }} / {{ picked.DB }} · {{ date(picked.At) }}</span
          >
          <button @click="restore(picked.ID)">返回恢复备份</button>
        </div>
        <div v-if="!sources.length" class="empty">
          <Database />
          <h3>还没有数据库连接</h3>
          <p>连接 MySQL 实例后可一次勾选多个数据库。</p>
        </div>
        <input
          v-if="sources.length"
          type="search"
          v-model="searchSchema"
          placeholder="搜索实例、地址或 Schema"
          aria-label="搜索实例、地址或 Schema"
          class="schema-search"
        />
        <div class="schema-tools row wrap" v-if="checked.length">
          <b>已选 {{ checked.length }} 个 Schema</b>
          <div class="actions">
            <button class="link" v-if="checked.length" @click="checked = []">
              清空选择
            </button>
            <button
              :disabled="!checked.length || busy || state.Busy"
              @click="backup()"
            >
              备份所选
            </button>
            <button :disabled="!checked.length" @click="planFor(null, false)">
              定时备份所选
            </button>
            <button
              class="primary"
              :disabled="!checked.length"
              @click="planFor(null, true)"
            >
              同步所选
            </button>
          </div>
        </div>
        <dialog ref="extraDialog" aria-label="添加 Schema">
          <h3>添加 Schema</h3>
          <p>
            {{ extra?.Name }} · {{ extra?.User }}@{{ extra?.Host }}:{{
              extra?.Port
            }}
          </p>
          <div class="row wrap">
            <b>新选 {{ extraIDs.length }} 个</b
            ><button
              class="link"
              @click="
                extraIDs = extraIDs.length
                  ? []
                  : extraNames.filter((db) => !stored(db))
              "
            >
              {{ extraIDs.length ? "清空选择" : "全选可用库" }}
            </button>
          </div>
          <div class="db-picker">
            <label class="toggle" v-for="db in extraNames" :key="db"
              ><input
                type="checkbox"
                v-if="!stored(db)"
                v-model="extraIDs"
                :value="db"
              /><input v-else type="checkbox" checked disabled />{{ db
              }}{{ stored(db) ? "（已保存）" : "" }}</label
            >
            <p v-if="!extraNames.length">
              未发现可见的业务库，请核对账号权限。
            </p>
          </div>
          <small
            >新添加的 Schema 默认开启写入保护。已保存的连接不会更改。</small
          >
          <footer>
            <button @click="extraDialog?.close()">取消</button
            ><button
              class="primary"
              :disabled="busy || !extraIDs.length"
              @click="addExtra"
            >
              保存所选 Schema
            </button>
          </footer>
        </dialog>
        <div v-if="sources.length && !groups.length" class="empty">
          没有匹配的 Schema
          <button class="link" @click="searchSchema = ''">清空搜索</button>
        </div>
        <section class="instance" v-for="g in groups" :key="g.key">
          <div class="row wrap">
            <Database class="statIcon" />
            <div class="connection-info">
              <b>{{ g.first.Name }}</b><small
                >{{ g.first.User }} @ {{ g.first.Host }}:{{
                  g.first.Port
                }}</small
              >
            </div>
            <button
              class="link"
              :disabled="busy || state.Busy"
              @click="expand(g.first)"
            >
              添加 Schema</button
            ><button @click="toggleGroup(g.rows)">
              {{
                g.rows.every((d) => checked.includes(d.ID))
                  ? "取消本组"
                  : "全选本组"
              }}
              · {{ g.rows.length }}
            </button>
          </div>
          <div class="entry connection" v-for="d in g.rows" :key="d.ID">
            <label class="connection-info toggle schema-check"
              ><input type="checkbox" :value="d.ID" v-model="checked" /><b>{{
                d.DB
              }}</b
              ><small v-if="d.Name !== g.first.Name">{{ d.Name }}</small>
            </label>
            <div class="actions">
              <button
                :class="['protection', { unlocked: d.AllowOverwrite }]"
                @click="protect(d)"
                :disabled="busy || state.Busy"
              >
                <component :is="d.AllowOverwrite ? ShieldOff : Shield" />{{
                  d.AllowOverwrite ? "允许覆盖" : "写入保护"
                }}
              </button>
              <button @click="backup(d.ID)" :disabled="busy || state.Busy">
                备份</button
              ><button class="active" @click="planFor(d, true)">同步</button
              ><button
                class="link"
                :aria-expanded="moreSchema === d.ID"
                @click="moreSchema = moreSchema === d.ID ? '' : d.ID"
              >
                {{ moreSchema === d.ID ? "收起" : "更多" }}
              </button>
            </div>
            <div class="actions schema-extra" v-if="moreSchema === d.ID">
              <button class="link" @click="planFor(d, false)">定时备份</button>
              <button
                class="link"
                @click="
                  go(2);
                  filterID = d.ID;
                "
              >
                备份记录
              </button>
              <button
                class="link"
                @click="
                  go(6);
                  form = { ...d, Password: '', CA: '' };
                "
              >
                编辑
              </button>
              <button
                class="link danger"
                @click="
                  deleting = d;
                  removeText = '';
                "
              >
                移除
              </button>
            </div>
          </div>
        </section>
        <p v-if="sources.length" class="hint">
          点击保护状态即可切换。写入保护限制本应用向这个 Schema
          恢复或同步数据，不影响 MySQL 账号权限。
        </p>
      </article>
      <section v-if="page === 6" class="grid">
        <form class="card" @submit.prevent="saveConnection">
          <h3>连接信息</h3>
          <label
            >连接名称<input
              :required="!!form.ID"
              v-model.trim="form.Name"
              placeholder="可选，默认使用主机地址"
          /></label>
          <div class="pair">
            <label
              >主机地址<input
                required
                v-model.trim="form.Host"
                @change="parseHost"
                placeholder="db.example.com" /></label
            ><label
              >端口<input
                required
                type="number"
                min="1"
                max="65535"
                v-model.number="form.Port"
            /></label>
          </div>
          <small
            >填写域名或 IP，也可粘贴 JDBC MySQL
            地址，自动拆分端口和库名。账号、密码和 TLS 需单独填写。</small
          >
          <label v-if="!catalog">
            >数据库名{{ form.ID ? "" : "（可留空，连接后勾选）"
            }}<input
              :required="!!form.ID"
              :disabled="!!form.ID"
              v-model.trim="form.DB"
              maxlength="64"
              pattern="[a-zA-Z0-9_]+"
              placeholder="例如：orders"
          /></label>
          <div class="pair">
            <label>用户名<input required v-model.trim="form.User" /></label
            ><label
              >密码<input
                :required="!form.ID"
                :placeholder="form.ID ? '留空保留原密码' : ''"
                type="password"
                v-model="form.Password"
                autocomplete="new-password"
            /></label>
          </div>
          <label
            >TLS 连接方式<select v-model="form.TLS" @change="form.CA = ''">
              <option value="VERIFY_IDENTITY">
                加密并验证服务器身份（推荐）
              </option>
              <option value="REQUIRED">仅加密传输</option>
              <option value="DISABLED">不加密</option>
            </select></label
          >
          <label v-if="form.TLS === 'VERIFY_IDENTITY'"
            >CA 证书（PEM）<input type="file" accept=".pem,.crt" @change="ca"
          /></label>
          <p v-else class="notice">
            {{
              form.TLS === "DISABLED"
                ? "连接未加密，仅在可信隔离网络使用。"
                : "仅加密传输，未验证服务端身份。"
            }}
          </p>
          <div v-if="catalog" class="db-picker">
            <div class="row wrap">
              <b>勾选 Schema · 已选 {{ selectedDBs.length }}</b
              ><button
                type="button"
                class="link"
                @click="
                  selectedDBs = selectedDBs.length
                    ? []
                    : catalog.Databases.filter((db) => !savedDB(db))
                "
              >
                {{ selectedDBs.length ? "清空选择" : "全选可用库" }}
              </button>
            </div>
            <label v-for="db in catalog.Databases" :key="db" class="toggle"
              ><input
                type="checkbox"
                v-model="selectedDBs"
                :value="db"
                :disabled="savedDB(db)"
              />{{ db }} {{ savedDB(db) ? "（已保存）" : "" }}</label
            >
            <small
              >仅列出账号可见、名称受支持的业务库，保存时检查表类型。</small
            >
          </div>
          <label v-if="!form.ID" class="toggle"
            ><input
              type="checkbox"
              v-model="form.AllowOverwrite"
            />允许将备份恢复到所选数据库</label
          >
          <small v-if="form.ID"
            >更改地址、账号、TLS
            或证书需重新输入密码。数据库和保护状态不会修改。</small
          ><small v-else
            >默认开启写入保护。勾选后可作为恢复目标，创建自动覆盖计划时需另行授权。</small
          >
          <footer>
            <button
              type="button"
              :disabled="busy || state.Busy"
              @click="
                form.ID ? act('test', { Source: form }, '连接成功') : discover()
              "
            >
              {{
                form.ID ? "测试连接" : catalog ? "重新连接" : "连接并列出数据库"
              }}</button><button
              type="button"
              @click="
                form = blank();
                go(1);
              "
            >
              取消</button
            ><button
              v-if="form.ID || catalog"
              class="primary"
              :disabled="
                busy || state.Busy || (!!catalog && !selectedDBs.length)
              "
            >
              {{ catalog ? "保存所选数据库" : "保存连接" }}
            </button>
          </footer>
        </form>
        <article class="card tips">
          <h3>连接前检查</h3>
          <p>当前支持仅含 InnoDB 普通表的 MySQL 数据库。</p>
          <p
            v-for="tip in [
              '确保 NAS 能访问数据库地址',
              '只需备份时，建议使用只读账号',
              '公网连接请验证证书和主机名',
              '覆盖目标需要读写、建表和删表权限',
            ]"
            :key="tip"
          >
            <CheckCircle2 />{{ tip }}
          </p>
        </article>
      </section>
      <article v-if="page === 3" class="card restore">
        <h3>选择备份和目标</h3>
        <div class="pair">
          <label
            >备份文件<select
              :disabled="!available.length"
              v-model="fileId"
              @change="selectBackup(fileId)"
            >
              <option value="">请选择备份</option>
              <option
                v-for="f in files"
                :key="f.ID"
                :value="f.ID"
                :disabled="f.Unavailable"
              >
                {{ f.Name }} / {{ f.DB }} · {{ date(f.At) }} ·
                {{ f.Kind === "回退" ? "回退备份" : f.Kind
                }}{{ f.Strategy ? " · " + f.Strategy : ""
                }}{{ f.Unavailable ? " · 文件异常" : "" }}
              </option>
            </select>
            <small v-if="picked"
              >{{
                originConnection
                  ? label(originConnection)
                  : picked.Name + " / " + picked.DB
              }}<br />{{ date(picked.At) }} · {{ picked.Tables }} 张表 ·
              {{ size(picked.Bytes)
              }}{{
                picked.Parent
                  ? " · 将按顺序恢复全量和 " + picked.Depth + " 份增量"
                  : ""
              }}</small
            >
          </label>
          <label
            >目标数据库<select
              v-model="targetId"
              :disabled="rollback || !picked || picked.Unavailable"
              @change="confirm = ''"
            >
              <option value="">请选择目标数据库</option>
              <option
                v-for="d in sources"
                :key="d.ID"
                :value="d.ID"
                :disabled="!d.AllowOverwrite || sameDatabase(d)"
              >
                {{ label(d)
                }}{{
                  !d.AllowOverwrite
                    ? " · 已保护"
                    : sameDatabase(d)
                      ? " · 与来源相同"
                      : ""
                }}
              </option>
            </select>
            <small v-if="target"
              >{{ target.User }} @ {{ target.Host }}:{{ target.Port }} /
              {{ target.DB }}</small
            >
          </label>
        </div>
        <div v-if="picked?.Unavailable" class="next-step">
          这份备份文件缺失或大小异常，请重新选择。
        </div>
        <div v-else-if="!available.length" class="next-step">
          <span>还没有可恢复的备份。</span
          ><button
            :disabled="busy || state.Busy"
            @click="sources.length ? backup() : go(6)"
          >
            {{ sources.length ? "立即备份" : "添加连接" }}
          </button>
        </div>
        <div
          v-else-if="
            picked &&
            (!targets.some((d) => !sameDatabase(d)) ||
              (rollback && !target?.AllowOverwrite))
          "
          class="next-step"
        >
          <span>{{
            rollback
              ? "回退前请先解除原连接的写入保护。"
              : "没有可用的恢复目标。请连接另一个数据库，或解除目标连接的写入保护。"
          }}</span>
          <button @click="go(1)">管理数据库</button>
        </div>
        <div class="db" v-if="picked && !picked.Unavailable">
          <ShieldCheck />覆盖前会先为目标数据库创建回退备份。备份失败时停止恢复。
        </div>
        <p v-if="rollback" class="warn">
          {{
            picked?.Tables === 0
              ? "这份回退备份为空，恢复将清空原数据库的所有表。"
              : "回退备份只能还原到创建它的原数据库。"
          }}
        </p>
        <p v-if="picked && !picked.Unavailable" class="warn">
          恢复会删除目标数据库中的现有表，再从备份重建。请先断开其他连接。若写入中断，可在备份记录中选择本次生成的回退备份，手动恢复。
        </p>
        <label
          >{{
            target ? "输入目标库名 " + target.DB + " 确认覆盖" : "确认目标库名"
          }}<input
            v-model="confirm"
            :disabled="
              !picked ||
              picked.Unavailable ||
              !target?.AllowOverwrite ||
              busy ||
              state.Busy
            "
            autocomplete="off"
            placeholder="请输入目标库名"
        /></label>
        <footer>
          <button @click="go(2)">取消</button
          ><button class="primary" :disabled="!canWrite" @click="transfer">
            确认恢复
          </button>
        </footer>
      </article>
      <Plans
        :seed="planSeed"
        v-if="page === 4 || page === 11"
        ref="plans"
        :show-runs="page === 11"
        :state="state"
        :busy="busy || state.Busy"
        :act="act"
        :api="api"
        :go="go"
      />
      <Settings
        v-if="page >= 7 && page <= 10"
        :key="page"
        :page="page"
        :state="state"
        :busy="busy || state.Busy"
        :act="act"
        :go="go"
      />
      <article v-if="page === 5" class="card">
        <p v-if="!state.Logs.length" class="empty">暂无操作日志</p>
        <div class="entry" v-for="l in state.Logs" :key="l.At">
          <small>{{ date(l.At) }}</small>{{ l.Message
          }}<em :class="{ bad: !l.OK }">{{ l.OK ? "成功" : "失败" }}</em>
        </div>
      </article>
      <div v-if="section.id === 7" class="mobile-account">
        <SourceLink /><a
          v-if="native"
          class="policy-link"
          href="./privacy.html"
          target="_blank"
          rel="noopener noreferrer"
          >隐私政策</a
        ><button class="logout" @click="logout">
          <LockKeyhole />{{ native ? "离开工作空间" : "退出工作空间" }}
        </button>
      </div>
      <dialog ref="access" aria-label="写入保护">
        <template v-if="editing">
          <h3>
            {{ editing.AllowOverwrite ? "开启写入保护" : "解除写入保护" }}
          </h3>
          <p class="endpoint">{{ label(editing) }}</p>
          <p v-if="editing.AllowOverwrite">
            开启后仍可备份，无法再向此连接恢复数据。
          </p>
          <template v-else>
            <p>
              解除后可将此数据库选为恢复目标。此操作不会修改数据或 MySQL 权限。
            </p>
            <label
              >输入库名 {{ editing.DB }} 确认<input
                v-model="accessConfirm"
                autocomplete="off"
                placeholder="请输入库名"
            /></label>
          </template>
          <footer>
            <button @click="access?.close()">取消</button>
            <button
              class="primary"
              :disabled="
                busy ||
                state.Busy ||
                (!editing.AllowOverwrite && accessConfirm !== editing.DB)
              "
              @click="changeProtection"
            >
              {{ editing.AllowOverwrite ? "开启保护" : "解除保护" }}
            </button>
          </footer>
        </template>
      </dialog>
      <dialog ref="modal" aria-label="立即备份" @close="showPicker = false">
        <h3>立即备份</h3>
        <p>每个选中的 Schema 生成一份独立的全量备份文件。</p>
        <SchemaPicker
          v-if="showPicker"
          :sources="sources"
          v-model="manualIDs"
        />
        <footer>
          <button @click="modal?.close()">取消</button
          ><button
            class="primary"
            :disabled="busy || state.Busy || !manualIDs.length"
            @click="
              modal?.close();
              manualIDs.length > 1
                ? act(
                    'backupMany',
                    { IDs: manualIDs },
                    '所选备份已完成并通过校验',
                  )
                : act('backup', { ID: manualIDs[0] }, '备份已完成并通过校验');
            "
          >
            开始备份
          </button>
        </footer>
      </dialog>
    </main>
  </div>
</template>
