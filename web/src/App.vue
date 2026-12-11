<template>
  <div class="app">
    <header class="topbar">
      <div class="bar-row main-row">
        <div class="brand">
          <span class="logo"></span>
          global-ai-memory
          <span class="ver">v1.1.4</span>
        </div>
        <nav class="nav">
          <router-link to="/">星图</router-link>
          <router-link to="/manage">管理</router-link>
        </nav>
      </div>
      <div class="bar-row stats" v-if="stats">
        <span class="chip" title="记忆总数"><b>{{ stats.total }}</b> 条记忆</span>
        <span class="chip c-sem" title="语义/事实">语义 {{ stats.by_type.semantic || 0 }}</span>
        <span class="chip c-epi" title="事件/进展">事件 {{ stats.by_type.episodic || 0 }}</span>
        <span class="chip c-pro" title="过程/方法">过程 {{ stats.by_type.procedural || 0 }}</span>
        <span class="chip hide-sm" title="倒排索引词数">{{ stats.index_terms }} 索引词</span>
      </div>
    </header>
    <main>
      <router-view />
    </main>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted } from 'vue'
import { getStats } from './api'

const stats = ref(null)
let timer = null

async function refresh() {
  try { stats.value = await getStats() } catch { /* server down */ }
}

function onChanged() { refresh() }

onMounted(() => {
  refresh()
  timer = setInterval(refresh, 30000)
  window.addEventListener('mem-changed', onChanged)
})
onUnmounted(() => {
  clearInterval(timer)
  window.removeEventListener('mem-changed', onChanged)
})
</script>

<style scoped>
.topbar {
  display: flex;
  align-items: center;
  gap: 28px;
  padding: 0 20px;
  height: 52px;
  background: var(--bg-soft);
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}
.brand { font-size: 15px; font-weight: 600; display: flex; align-items: center; gap: 8px; white-space: nowrap; }
.brand .ver { font-size: 11px; font-weight: 400; color: var(--text-dim); border: 1px solid var(--border); border-radius: 4px; padding: 1px 5px; }
.logo {
  width: 10px; height: 10px; border-radius: 50%;
  background: radial-gradient(circle at 35% 35%, #8fc0ff, var(--accent) 60%, #2b4f8f);
  box-shadow: 0 0 10px rgba(91, 143, 249, .7);
}
.nav { display: flex; gap: 4px; }
.nav a {
  color: var(--text-dim);
  padding: 6px 14px;
  border-radius: 6px;
  font-size: 14px;
}
.nav a:hover { color: var(--text); background: var(--bg-card); }
.nav a.router-link-active { color: var(--accent); background: rgba(91, 143, 249, .12); }
.stats { margin-left: auto; display: flex; gap: 8px; }
.chip {
  font-size: 12px;
  color: var(--text-dim);
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 3px 10px;
  white-space: nowrap;
}
.chip b { color: var(--text); }
.c-sem { border-color: rgba(91, 143, 249, .45); }
.c-epi { border-color: rgba(90, 216, 166, .45); }
.c-pro { border-color: rgba(154, 123, 220, .45); }

/* 手机布局：顶栏折两行，品牌+导航一行，统计一行 */
@media (max-width: 768px) {
  .topbar { height: auto; flex-direction: column; align-items: stretch; gap: 0; padding: 0; }
  .bar-row { display: flex; align-items: center; justify-content: space-between; padding: 0 14px; }
  .main-row { height: 46px; }
  .brand { font-size: 14px; }
  .brand .ver { display: none; }
  .nav a { padding: 7px 12px; font-size: 13px; }
  .stats {
    margin-left: 0;
    padding: 0 14px 8px;
    gap: 6px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .stats::-webkit-scrollbar { display: none; }
  .chip { padding: 2px 8px; flex-shrink: 0; }
  .hide-sm { display: none; }
}
</style>
