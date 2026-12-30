<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { HardDrive, Bell, Trash2 } from "lucide-vue-next";
import {
  amount,
  stamp,
  type OperationsState,
  type Archive,
} from "./operations";
const props = defineProps<{
  page: number;
  state: OperationsState;
  busy: boolean;
  act: (a: string, q: object, msg: string) => Promise<boolean | undefined>;
  go: (page: number) => void;
}>();
const path = ref(""),
  name = ref(""),
  address = ref("");
const pending = ref<{
  title: string;
  desc: string;
  action: string;
  data: object;
  button: string;
}>();
const selected = ref<string[]>([]);
const eligible = computed(() => new Set(props.state.Cleanup.Eligible));
const candidates = computed(() =>
  props.state.Files.filter((f) => eligible.value.has(f.ID)),
);
const trashed = computed(() => props.state.Files.filter((f) => f.Trash));
const byID = (id: string) => props.state.Locations.find((x) => x.ID === id);
const size = (list: Archive[]) => amount(list.reduce((n, x) => n + x.Bytes, 0));
function review(
  title: string,
  desc: string,
  action: string,
  data: object,
  button: string,
) {
  pending.value = { title, desc, action, data, button };
}
function trash() {
  const list = candidates.value.filter((f) => selected.value.includes(f.ID));
  if (!list.length) return;
  review(
    "移入回收站 · " + list.length + " 份 · " + size(list),
    "仍占用存储空间，可在回收站还原。\n" +
      list
        .map(
          (f) =>
            f.Name +
            " · " +
            stamp(f.At) +
            " · " +
            byID(f.Store)?.Name +
            " · " +
            amount(f.Bytes),
        )
        .join("\n"),
    "trash",
    {
      IDs: list.map((f) => f.ID),
      Batch: props.state.Cleanup.Batch,
      Confirm: "移入回收站",
    },
    "确认移入回收站",
  );
}
async function execute() {
  const p = pending.value;
  if (!p) return;
  pending.value = undefined;
  await props.act(p.action, p.data, "操作已完成");
}
watch(
  () => props.state.Cleanup.Batch,
  () => {
    selected.value = [];
  },
);
async function add() {
  if (
    await props.act(
      "addLocation",
      { Name: name.value, Target: path.value },
      "位置已登记",
    )
  ) {
    name.value = path.value = "";
  }
}
async function channel() {
  if (
    await props.act(
      "hook",
      { Target: address.value },
      "通知地址已保存，未发送测试消息",
    )
  )
    address.value = "";
}
const limit = ref(20);
</script>
<template>
  <section class="operations">
    <template v-if="page === 7">
      <article class="card stack">
        <h3>可用位置</h3>
        <div v-for="l in state.Locations" :key="l.ID" class="job">
          <div class="row">
            <div>
              <b><HardDrive /> {{ l.Name }}</b
              ><small>{{ l.Path }}</small>
            </div>
            <em :class="{ bad: l.Offline }">{{
              l.Offline ? "离线" : "已连接"
            }}</em>
          </div>
          <div class="three">
            <div>
              <small>可用空间</small>{{ l.Offline ? "—" : amount(l.Free) }}
            </div>
            <div><small>备份占用</small>{{ amount(l.Used) }}</div>
            <div><small>回收站占用</small>{{ amount(l.Trash) }}</div>
          </div>
          <p>
            关联计划 ·
            {{
              state.Jobs.filter((j) => j.Store === l.ID)
                .map((j) => j.Name)
                .join("、") || "无"
            }}
          </p>
          <div class="actions">
            <button
              class="link"
              :disabled="busy"
              @click="act('probe', { ID: l.ID }, '已通过位置读写检查')"
            >
              检查位置</button
            ><button @click="go(10)" class="link">查看回收站</button
            ><button
              v-if="l.ID"
              class="link danger"
              @click="
                review(
                  '解除存储关联',
                  l.Name + ' · ' + l.Path,
                  'removeLocation',
                  { ID: l.ID, Confirm: l.Name },
                  '确认解绑',
                )
              "
            >
              解绑
            </button>
          </div>
        </div>
      </article>
      <form class="card" @submit.prevent="add">
        <h3>登记位置</h3>
        <template v-if="state.UGOS">
          <p>
            请在绿联应用中心的数据酷设置中，授权一个可读写的文件夹。此处会自动刷新，只列出已获读写权限的目录。
          </p>
          <p v-if="state.GrantsUnavailable" class="bad" role="alert">
            无法获取绿联授权目录。已暂停使用这些位置，请检查系统服务和权限。
          </p>
          <p class="warn">
            卸载应用会删除应用私有目录、连接配置和备份记录。建议将定时备份存入授权目录，卸载前另存重要文件。
          </p>
        </template>
        <p v-else>
          服务只能使用 DATABASS_STORAGE_ROOTS
          明确授权的共享目录。登记后，创建或编辑计划时可选这个位置。
        </p>
        <div class="pair">
          <label
            >位置名称<input
              required
              v-model.trim="name"
              placeholder="例如：存档盘" /></label
          ><label
            >授权目录<select required v-model="path">
              <option value="" disabled>
                {{ state.Roots.length ? "选择目录" : "没有额外授权目录" }}
              </option>
              <option v-for="root in state.Roots" :key="root">
                {{ root }}
              </option>
            </select></label
          >
        </div>
        <footer>
          <button
            class="primary"
            :disabled="busy || !path || !state.Roots.includes(path)"
          >
            登记位置
          </button>
        </footer>
      </form></template
    >
    <template v-if="page === 8">
      <article v-if="state.UGOS" class="card stack">
        <h3><Bell /> 绿联系统通知</h3>
        <p>
          在定时备份计划中开启后，管理员会在绿联通知中心收到备份结果和存储告警。站内记录始终保留。
        </p>
        <footer>
          <button
            :disabled="busy"
            @click="act('testSystem', {}, '绿联通知中心已接收测试消息')"
          >
            向管理员发送测试通知
          </button>
        </footer>
      </article>
      <form v-else class="card stack" @submit.prevent="channel">
        <div class="row">
          <h3>Webhook</h3>
          <em>{{ state.Configured ? "已配置" : "仅站内" }}</em>
        </div>
        <p>
          使用 DATABASS_WEBHOOK_HOSTS 授权的 HTTPS
          地址。保存不会发送消息，请在计划中单独启用。
        </p>
        <label
          >接收地址<input
            required
            type="password"
            autocomplete="new-password"
            v-model.trim="address"
            :placeholder="
              state.Configured ? '已保存，填写新地址以替换' : 'https://…'
            "
        /></label>
        <footer class="wrap">
          <button
            v-if="state.Configured"
            type="button"
            class="danger"
            @click="
              review(
                '停用 Webhook',
                '将停止待发送的外部通知，站内记录保留。',
                'disableHook',
                {},
                '确认停用',
              )
            "
          >
            停用
          </button>
          <button
            v-if="state.Configured"
            type="button"
            :disabled="busy"
            @click="act('testHook', {}, '测试消息已送达')"
          >
            发送测试通知</button
          ><button class="primary" :disabled="busy || !address">
            保存地址
          </button>
        </footer>
      </form>
      <article class="card">
        <h3><Bell /> 站内通知</h3>
        <p class="empty" v-if="!state.Notices.length">暂无通知</p>
        <div
          class="entry"
          v-for="e in state.Notices.slice(0, limit)"
          :key="e.ID"
        >
          <div>
            <b>{{ e.Name }} · {{ e.Message }}</b
            ><small>{{ stamp(e.At) }}</small>
          </div>
          <em :class="{ bad: e.Delivery === '未送达' }"
            >{{ e.System ? "绿联 · " : "" }}{{ e.Delivery }}</em
          >
          <button
            v-if="e.Delivery === '未送达'"
            :disabled="busy"
            @click="act('resend', { ID: e.ID }, '通知已加入重发队列')"
          >
            重发通知
          </button>
        </div>
        <button
          v-if="state.Notices.length > limit"
          class="link"
          @click="limit += 20"
        >
          查看更多
        </button>
      </article></template
    >
    <template v-if="page === 9">
      <div class="row wrap stack">
        <button @click="go(2)">返回备份记录</button
        ><button @click="go(10)">查看回收站</button>
      </div>
      <article class="card stack">
        <h3>
          超出保留范围 · {{ candidates.length }} 份 · {{ size(candidates) }}
        </h3>
        <p>按计划和自然日、周、月的保留规则计算。移入回收站后仍占用空间。</p>
        <p class="empty" v-if="!candidates.length">暂无可清理的备份</p>
        <label class="toggle" v-for="f in candidates" :key="f.ID"
          ><input type="checkbox" v-model="selected" :value="f.ID" /><span
            >{{ f.Name }} / {{ f.DB }} · {{ stamp(f.At)
            }}<small
              >{{ byID(f.Store)?.Name }} · {{ amount(f.Bytes) }}</small
            ></span
          ></label
        >
        <footer>
          <button @click="trash" :disabled="busy || !selected.length">
            <Trash2 />移入回收站（{{ selected.length }}）
          </button>
        </footer>
      </article>
      <article class="card">
        <h3>受保护的文件</h3>
        <p>手动备份、回退备份、重要文件与未设置保留规则的文件不参与清理。</p>
        <div
          v-for="f in state.Files.filter((f) => !f.Trash).slice(0, limit)"
          :key="f.ID"
        >
          <div v-if="!eligible.has(f.ID)" class="entry">
            <span>{{ f.Name }} · {{ stamp(f.At) }}</span
            ><small>{{
              state.Cleanup.Protected[f.ID] ||
              (f.Pinned
                ? "重要文件"
                : f.Kind === "自动"
                  ? "全部保留"
                  : f.Kind + "备份")
            }}</small>
          </div>
        </div>
        <button
          class="link"
          v-if="state.Files.length > limit"
          @click="limit += 30"
        >
          查看更多
        </button>
      </article>
    </template>
    <article class="card" v-if="page === 10">
      <div class="row wrap">
        <h3>已移入 · {{ trashed.length }} 份 · {{ size(trashed) }}</h3>
        <button class="link" @click="go(9)">清理建议</button>
      </div>
      <p v-if="!trashed.length" class="empty">回收站为空</p>
      <div class="entry wrap" v-for="f in trashed" :key="f.ID">
        <div>
          <b>{{ f.Name }} · {{ stamp(f.At) }}</b
          ><small
            >{{ byID(f.Store)?.Name }} / {{ f.Folder }} · {{ amount(f.Bytes) }}
            {{ f.Issue }}</small
          >
        </div>
        <div class="actions">
          <button
            :disabled="busy || f.Unavailable"
            @click="act('recover', { ID: f.ID }, '已还原到备份记录')"
          >
            还原文件
          </button>
          <button
            class="danger"
            :disabled="busy || f.Unavailable"
            @click="
              review(
                '永久删除这份备份？',
                f.Name +
                  ' · ' +
                  stamp(f.At) +
                  ' · ' +
                  amount(f.Bytes) +
                  ' · ' +
                  byID(f.Store)?.Name +
                  '。删除后无法从回收站还原。',
                'purge',
                { ID: f.ID, Confirm: '永久删除 ' + f.ID },
                '确认永久删除',
              )
            "
          >
            永久删除
          </button>
        </div>
      </div>
    </article>
    <div class="shade" v-if="pending" @keydown.esc="pending = undefined">
      <div class="card" role="dialog" aria-modal="true">
        <h3>{{ pending.title }}</h3>
        <p style="white-space: pre-wrap">{{ pending.desc }}</p>
        <footer>
          <button autofocus @click="pending = undefined">取消</button
          ><button :disabled="busy" class="danger" @click="execute">
            {{ pending.button }}
          </button>
        </footer>
      </div>
    </div>
  </section>
</template>
