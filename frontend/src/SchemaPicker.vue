<script setup lang="ts">
import { Database } from "lucide-vue-next";
import { computed, ref } from "vue";
import type { OperationsState } from "./operations";
type Source = OperationsState["Sources"][number];
const props = defineProps<{
  sources: Source[];
  names?: (d: Source) => string;
}>();
const ids = defineModel<string[]>({ required: true });
const search = ref("");
const groups = computed(() => {
  const map = new Map<string, Source[]>();
  const q = search.value.trim().toLowerCase();
  for (const d of props.sources) {
    if (
      q &&
      ![d.Name, d.User, d.Host, d.DB].some((v) => v.toLowerCase().includes(q))
    )
      continue;
    const key = JSON.stringify([d.UUID, d.Host, d.Port, d.User]);
    const rows = map.get(key) || [];
    rows.push(d);
    map.set(key, rows);
  }
  return Array.from(map, ([key, rows]) => ({ key, rows, d: rows[0] }));
});
function toggle(rows: Source[]) {
  const next = new Set(ids.value);
  const remove = rows.every((d) => next.has(d.ID));
  for (const d of rows)
    if (remove) next.delete(d.ID);
    else next.add(d.ID);
  ids.value = [...next];
}
</script>
<template>
  <div class="schema-picker">
    <div class="row wrap">
      <b>勾选来源 Schema · 已选 {{ ids.length }}</b
      ><button type="button" class="link" v-if="ids.length" @click="ids = []">
        清空选择
      </button>
    </div>
    <input
      type="search"
      v-if="sources.length > 5"
      aria-label="筛选 Schema"
      placeholder="搜索 Schema 或实例"
      v-model="search"
    />
    <div class="schema-scroll">
      <div v-for="g in groups" :key="g.key">
        <div class="row wrap schema-group">
          <span
            ><Database />
            {{
              names
                ? names(g.d)
                : g.d.Name + " · " + g.d.User + "@" + g.d.Host + ":" + g.d.Port
            }}</span
          >
          <button type="button" class="link" @click="toggle(g.rows)">
            {{
              g.rows.every((d) => ids.includes(d.ID)) ? "取消本组" : "全选本组"
            }}
          </button>
        </div>
        <label
          v-for="d in g.rows"
          class="toggle"
          :key="d.ID"
          :class="{ checked: ids.includes(d.ID) }"
          ><input type="checkbox" :value="d.ID" v-model="ids" />{{
            d.DB
          }}</label
        >
      </div>
      <p v-if="!groups.length">没有匹配的 Schema</p>
    </div>
  </div>
</template>
