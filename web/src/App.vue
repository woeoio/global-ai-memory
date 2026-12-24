<template>
  <div class="console">
    <!-- 全屏 3D 全息场景 -->
    <HoloScene :memories="memories" @select="openDetail" />

    <!-- 顶部 HUD -->
    <header class="hud-top">
      <div class="brand-block">
        <div class="brand-mark">
          <span class="ring r1"></span><span class="ring r2"></span><span class="core"></span>
        </div>
        <div class="brand-text">
          <div class="title">GLOBAL AI MEMORY</div>
          <div class="subtitle">全局记忆中枢 <span class="sep">/</span> HOLO CONSOLE</div>
        </div>
        <div class="ver">v1.2.0</div>
      </div>

      <div class="sys-status">
        <span class="live-dot"></span>
        <span class="st-label">SYSTEM ONLINE</span>
        <span class="clock">{{ clock }}</span>
      </div>
    </header>

    <!-- 右侧入口导航（透明玻璃按钮） -->
    <nav class="rail" aria-label="功能入口">
      <div class="rail-cap">
        <span class="cap-line"></span>
        <span class="cap-txt">MODULES</span>
        <span class="cap-line"></span>
      </div>
      <button v-for="item in entries" :key="item.key"
              class="rail-btn" :class="{ active: panel === item.key }"
              @click="openPanel(item.key)">
        <span class="rb-icon" v-html="item.icon"></span>
        <span class="rb-label">
          <b>{{ item.label }}</b>
          <i>{{ item.en }}</i>
        </span>
        <span class="rb-arrow">›</span>
      </button>
    </nav>

    <!-- 底部左侧统计 HUD -->
    <section class="hud-stats" v-if="stats">
      <div class="hs-head">
        <span class="hs-dot"></span> MEMORY CORTEX · 实时统计
      </div>
      <div class="hs-grid">
        <div class="hs-cell hero">
          <div class="hs-val">{{ stats.total ?? 0 }}</div>
          <div class="hs-key">记忆总量 <span>NEURONS</span></div>
        </div>
        <div class="hs-cell">
          <div class="hs-val c-sem">{{ stats.by_type?.semantic || 0 }}</div>
          <div class="hs-key">语义 <span>SEMANTIC</span></div>
        </div>
        <div class="hs-cell">
          <div class="hs-val c-epi">{{ stats.by_type?.episodic || 0 }}</div>
          <div class="hs-key">事件 <span>EPISODIC</span></div>
        </div>
        <div class="hs-cell">
          <div class="hs-val c-pro">{{ stats.by_type?.procedural || 0 }}</div>
          <div class="hs-key">过程 <span>PROCEDURAL</span></div>
        </div>
        <div class="hs-cell">
          <div class="hs-val c-idx">{{ stats.index_terms || 0 }}</div>
          <div class="hs-key">索引词 <span>INDEX</span></div>
        </div>
      </div>
      <div class="hs-foot">
        <span>用户 {{ Object.keys(stats.by_user || {}).length }}</span>
        <span class="hs-sep">·</span>
        <span>更新于 {{ updatedAt }}</span>
      </div>
    </section>

    <!-- 底部中间提示 -->
    <div class="hud-hint">
      <span class="hint-key">拖拽</span> 旋转大脑
      <span class="hint-div">/</span>
      <span class="hint-key">滚轮</span> 缩放漫游
      <span class="hint-div">/</span>
      <span class="hint-key">悬停</span> 查看神经元
      <span class="hint-div">/</span>
      <span class="hint-key">点击</span> 展开记忆
    </div>

    <!-- 底部右侧图例 -->
    <div class="hud-legend">
      <span><i style="--c:#35d0ff"></i>语义</span>
      <span><i style="--c:#ff9d5c"></i>事件</span>
      <span><i style="--c:#b98cff"></i>过程</span>
      <span><i style="--c:#ffd36e"></i>标签枢纽</span>
    </div>

    <!-- 装饰角 -->
    <div class="corner tl"></div><div class="corner tr"></div>
    <div class="corner bl"></div><div class="corner br"></div>

    <!-- 抽屉遮罩 -->
    <transition name="mask">
      <div v-if="panel" class="drawer-mask" @click="closePanel"></div>
    </transition>

    <!-- 抽屉 -->
    <transition name="drawer">
      <aside v-if="panel" class="drawer" :class="{ wide: panel === 'manage' || panel === 'graph' }">
        <div class="drawer-glow"></div>
        <div class="drawer-head">
          <div class="dh-icon" v-html="activeEntry?.icon"></div>
          <div class="dh-title">
            <b>{{ activeEntry?.label }}</b>
            <i>{{ activeEntry?.en }} · {{ activeEntry?.desc }}</i>
          </div>
          <button class="dh-close" @click="closePanel" title="关闭 (Esc)">✕</button>
        </div>
        <div class="drawer-body">
          <component :is="panelComponent" :memory="detailMemory" @close="closePanel" @edit="openPanel('manage')" />
        </div>
      </aside>
    </transition>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import HoloScene from './components/HoloScene.vue'
import GraphView from './views/GraphView.vue'
import ManageView from './views/ManageView.vue'
import QualityPanel from './components/panels/QualityPanel.vue'
import IndexPanel from './components/panels/IndexPanel.vue'
import SystemPanel from './components/panels/SystemPanel.vue'
import DetailPanel from './components/panels/DetailPanel.vue'
import { getStats, getMemories } from './api'

const ICON = {
  graph: '<svg viewBox="0 0 24 24"><circle cx="6" cy="7" r="2.2"/><circle cx="18" cy="6" r="1.8"/><circle cx="13" cy="17" r="2.4"/><circle cx="5" cy="18" r="1.4"/><path d="M8 8l3 7M8 7l8-1M15 17l-1-9M11 18l-5 0"/></svg>',
  manage: '<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="5" rx="1.5"/><rect x="3" y="11" width="18" height="5" rx="1.5"/><rect x="3" y="18" width="18" height="3" rx="1.5"/><circle cx="6.5" cy="6.5" r=".9" fill="#06101e" stroke="none"/><circle cx="6.5" cy="13.5" r=".9" fill="#06101e" stroke="none"/></svg>',
  quality: '<svg viewBox="0 0 24 24"><path d="M4 19V5M4 19h16"/><path d="M7 16l3-5 3 3 5-8"/><circle cx="18" cy="6" r="1.3"/></svg>',
  index: '<svg viewBox="0 0 24 24"><path d="M5 4h11l3 3v13H5z"/><path d="M8 10h8M8 14h8M8 18h5"/></svg>',
  system: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M19 5l-2 2M7 17l-2 2"/></svg>'
}

const entries = [
  { key: 'graph',   label: '神经星图', en: 'NEURAL GRAPH',  desc: '记忆神经元关系网络', icon: ICON.graph,   comp: GraphView },
  { key: 'manage',  label: '记忆矩阵', en: 'MEMORY MATRIX', desc: '检索 / 编辑 / 管理全部记忆', icon: ICON.manage,  comp: ManageView },
  { key: 'quality', label: '检索质量', en: 'RETRIEVAL QUALITY', desc: '词法命中率与低分诊断', icon: ICON.quality, comp: QualityPanel },
  { key: 'index',   label: '锚点索引', en: 'ANCHOR INDEX',  desc: '生成客户端冷启动锚点', icon: ICON.index,   comp: IndexPanel },
  { key: 'system',  label: '系统设置', en: 'SYSTEM',        desc: '快照 / 服务状态 / 关于', icon: ICON.system,  comp: SystemPanel }
]

const stats = ref(null)
const memories = ref([])
const panel = ref('')
const detailMemory = ref(null)
const clock = ref('')
const updatedAt = ref('--:--')
let timer = null, clockTimer = null

const activeEntry = computed(() => entries.find(e => e.key === panel.value) || null)
const panelComponent = computed(() => {
  if (panel.value === 'detail') return DetailPanel
  return activeEntry.value?.comp || null
})

function openPanel(key) {
  detailMemory.value = null
  panel.value = key
}
function openDetail(memory) {
  detailMemory.value = memory
  panel.value = 'detail'
}
function closePanel() { panel.value = '' }

function onKey(e) { if (e.key === 'Escape') closePanel() }

async function refresh() {
  try {
    const [s, m] = await Promise.all([getStats(), getMemories()])
    stats.value = s
    memories.value = m.memories || []
    updatedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    // 服务不可达时保持上一帧数据
    console.warn('[Console] refresh failed:', e.message)
  }
}

function onChanged() { refresh() }

onMounted(() => {
  refresh()
  timer = setInterval(refresh, 30000)
  clockTimer = setInterval(() => {
    clock.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  }, 1000)
  clock.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  window.addEventListener('keydown', onKey)
  window.addEventListener('mem-changed', onChanged)
})
onUnmounted(() => {
  clearInterval(timer)
  clearInterval(clockTimer)
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('mem-changed', onChanged)
})
</script>

<style scoped>
.console {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: #03060e;
  font-family: -apple-system, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif;
}

/* ===== 顶部 HUD ===== */
.hud-top {
  position: absolute; top: 0; left: 0; right: 0; z-index: 4;
  display: flex; align-items: flex-start; justify-content: space-between;
  padding: 26px 30px; pointer-events: none;
}
.brand-block { display: flex; align-items: center; gap: 14px; }
.brand-mark { position: relative; width: 40px; height: 40px; flex-shrink: 0; }
.brand-mark .ring { position: absolute; inset: 0; border-radius: 50%; border: 1px solid rgba(90, 200, 255, .5); }
.brand-mark .r1 { animation: spin 9s linear infinite; border-style: dashed; }
.brand-mark .r2 { inset: 6px; border-color: rgba(255, 180, 100, .45); animation: spin 6s linear infinite reverse; }
.brand-mark .core {
  position: absolute; inset: 14px; border-radius: 50%;
  background: radial-gradient(circle, #bff3ff, #35d0ff 55%, transparent 72%);
  box-shadow: 0 0 16px #35d0ff; animation: breathe 2.6s ease-in-out infinite;
}
@keyframes spin { to { transform: rotate(360deg); } }
@keyframes breathe { 50% { transform: scale(1.25); opacity: .75; } }
.brand-text .title {
  font-size: 19px; font-weight: 700; letter-spacing: .22em; line-height: 1.1;
  color: #eaf6ff; text-shadow: 0 0 18px rgba(80, 200, 255, .45);
}
.brand-text .subtitle { font-size: 11px; letter-spacing: .16em; color: #6d8bab; margin-top: 5px; }
.brand-text .sep { color: #35506e; margin: 0 4px; }
.ver {
  align-self: flex-start; font-size: 10px; letter-spacing: .1em; color: #7fd4ff;
  border: 1px solid rgba(90, 200, 255, .3); border-radius: 4px; padding: 3px 7px;
  background: rgba(20, 50, 80, .35);
}
.sys-status { display: flex; align-items: center; gap: 9px; font-size: 11px; letter-spacing: .12em; }
.live-dot {
  width: 7px; height: 7px; border-radius: 50%; background: #4dffa8;
  box-shadow: 0 0 10px #4dffa8; animation: blink 1.8s ease-in-out infinite;
}
@keyframes blink { 50% { opacity: .35; } }
.st-label { color: #6fd6a5; }
.clock { color: #8fb4d8; font-variant-numeric: tabular-nums; margin-left: 8px; font-size: 12px; }

/* ===== 右侧入口导航 ===== */
.rail {
  position: absolute; right: 26px; top: 50%; transform: translateY(-50%); z-index: 4;
  display: flex; flex-direction: column; gap: 10px; width: 232px;
}
.rail-cap { display: flex; align-items: center; gap: 10px; margin: 0 0 4px 4px; }
.cap-line { height: 1px; flex: 1; background: linear-gradient(90deg, transparent, rgba(90, 200, 255, .4)); }
.cap-line:last-child { background: linear-gradient(90deg, rgba(90, 200, 255, .4), transparent); }
.cap-txt { font-size: 10px; letter-spacing: .25em; color: #5b7d9e; }
.rail-btn {
  position: relative; display: flex; align-items: center; gap: 13px;
  width: 100%; padding: 11px 14px; text-align: left; cursor: pointer;
  color: #cfe4f7; font-family: inherit;
  background: linear-gradient(100deg, rgba(16, 34, 58, .55), rgba(10, 24, 42, .32));
  border: 1px solid rgba(90, 170, 235, .22); border-radius: 10px;
  backdrop-filter: blur(9px); -webkit-backdrop-filter: blur(9px);
  transition: transform .22s, border-color .22s, background .22s, box-shadow .22s;
  overflow: hidden;
}
.rail-btn::before {
  content: ''; position: absolute; left: 0; top: 0; bottom: 0; width: 2px;
  background: linear-gradient(180deg, transparent, #35d0ff, transparent);
  opacity: 0; transition: opacity .22s;
}
.rail-btn:hover, .rail-btn.active {
  transform: translateX(-6px);
  border-color: rgba(90, 210, 255, .6);
  background: linear-gradient(100deg, rgba(24, 58, 92, .7), rgba(12, 32, 56, .45));
  box-shadow: 0 0 26px rgba(40, 170, 255, .16), inset 0 0 20px rgba(40, 170, 255, .06);
}
.rail-btn:hover::before, .rail-btn.active::before { opacity: 1; }
.rb-icon { width: 24px; height: 24px; flex-shrink: 0; display: grid; place-items: center; }
.rb-icon :deep(svg) {
  width: 22px; height: 22px; fill: none; stroke: #6fd0ff; stroke-width: 1.5;
  stroke-linecap: round; stroke-linejoin: round;
}
.rail-btn.active .rb-icon :deep(svg) { stroke: #bff0ff; filter: drop-shadow(0 0 5px #35d0ff); }
.rb-label { display: flex; flex-direction: column; gap: 2px; flex: 1; min-width: 0; }
.rb-label b { font-size: 13.5px; font-weight: 600; letter-spacing: .04em; }
.rb-label i { font-style: normal; font-size: 9px; letter-spacing: .14em; color: #5f82a4; }
.rb-arrow { font-size: 18px; color: #4d7ba6; opacity: 0; transform: translateX(-6px); transition: all .22s; }
.rail-btn:hover .rb-arrow, .rail-btn.active .rb-arrow { opacity: 1; transform: none; }

/* ===== 底部统计 HUD ===== */
.hud-stats {
  position: absolute; left: 30px; bottom: 28px; z-index: 4; width: 460px;
  padding: 16px 18px 14px; border-radius: 12px;
  background: linear-gradient(135deg, rgba(12, 28, 50, .68), rgba(8, 18, 34, .5));
  border: 1px solid rgba(80, 170, 235, .2);
  backdrop-filter: blur(11px); -webkit-backdrop-filter: blur(11px);
  box-shadow: 0 10px 40px rgba(0, 0, 0, .4), inset 0 1px 0 rgba(150, 220, 255, .07);
}
.hs-head { font-size: 10px; letter-spacing: .16em; color: #6d93b8; display: flex; align-items: center; gap: 7px; margin-bottom: 13px; }
.hs-dot { width: 5px; height: 5px; border-radius: 50%; background: #35d0ff; box-shadow: 0 0 8px #35d0ff; }
.hs-grid { display: grid; grid-template-columns: 1.35fr repeat(4, 1fr); gap: 8px; }
.hs-cell { border-left: 1px solid rgba(90, 160, 220, .14); padding-left: 10px; }
.hs-cell.hero { border-left: none; padding-left: 0; }
.hs-val { font-size: 22px; font-weight: 600; line-height: 1; font-variant-numeric: tabular-nums; color: #dcefff; }
.hs-cell.hero .hs-val { font-size: 30px; color: #fff; text-shadow: 0 0 20px rgba(90, 210, 255, .6); }
.c-sem { color: #35d0ff !important; } .c-epi { color: #ff9d5c !important; }
.c-pro { color: #b98cff !important; } .c-idx { color: #ffd36e !important; }
.hs-key { font-size: 10px; color: #8aa9c6; margin-top: 6px; white-space: nowrap; }
.hs-key span { display: block; font-size: 7.5px; letter-spacing: .1em; color: #4c6a88; margin-top: 2px; }
.hs-foot { margin-top: 13px; padding-top: 10px; border-top: 1px solid rgba(90, 160, 220, .14); font-size: 10px; color: #587797; display: flex; gap: 8px; }
.hs-sep { color: #35506e; }

/* ===== 底部提示 / 图例 ===== */
.hud-hint {
  position: absolute; bottom: 30px; left: 50%; transform: translateX(-50%); z-index: 4;
  font-size: 11px; color: #5f7f9f; white-space: nowrap; pointer-events: none;
}
.hint-key { color: #86b6d8; border: 1px solid rgba(90, 170, 235, .25); border-radius: 4px; padding: 2px 6px; margin: 0 2px; }
.hint-div { color: #35506e; margin: 0 6px; }
.hud-legend {
  position: absolute; right: 30px; bottom: 30px; z-index: 4;
  display: flex; gap: 14px; font-size: 10px; color: #7597b6; pointer-events: none;
}
.hud-legend span { display: flex; align-items: center; gap: 5px; }
.hud-legend i { width: 7px; height: 7px; border-radius: 50%; background: var(--c); box-shadow: 0 0 8px var(--c); }

/* ===== 装饰角 ===== */
.corner { position: absolute; width: 22px; height: 22px; z-index: 3; pointer-events: none; border-color: rgba(90, 190, 255, .38); }
.corner.tl { top: 14px; left: 14px; border-top: 1px solid; border-left: 1px solid; }
.corner.tr { top: 14px; right: 14px; border-top: 1px solid; border-right: 1px solid; }
.corner.bl { bottom: 14px; left: 14px; border-bottom: 1px solid; border-left: 1px solid; }
.corner.br { bottom: 14px; right: 14px; border-bottom: 1px solid; border-right: 1px solid; }

/* ===== 抽屉 ===== */
.drawer-mask {
  position: absolute; inset: 0; z-index: 8;
  background: rgba(2, 6, 14, .55); backdrop-filter: blur(3px); -webkit-backdrop-filter: blur(3px);
}
.drawer {
  position: absolute; top: 0; right: 0; bottom: 0; z-index: 9;
  width: min(620px, 92vw); display: flex; flex-direction: column;
  background: linear-gradient(160deg, rgba(11, 26, 46, .97), rgba(6, 15, 29, .98));
  border-left: 1px solid rgba(90, 200, 255, .3);
  box-shadow: -20px 0 70px rgba(0, 0, 0, .6), -1px 0 30px rgba(40, 170, 255, .12);
  backdrop-filter: blur(20px); -webkit-backdrop-filter: blur(20px);
}
.drawer.wide { width: 80vw; }
.drawer-glow {
  position: absolute; left: -1px; top: 0; bottom: 0; width: 2px;
  background: linear-gradient(180deg, transparent, #35d0ff 30%, #b98cff 70%, transparent);
  opacity: .7;
}
.drawer-head {
  display: flex; align-items: center; gap: 13px; flex-shrink: 0;
  padding: 20px 22px; border-bottom: 1px solid rgba(90, 170, 235, .18);
  background: linear-gradient(90deg, rgba(30, 70, 110, .18), transparent);
}
.dh-icon { width: 34px; height: 34px; display: grid; place-items: center; border-radius: 8px; background: rgba(40, 140, 210, .12); border: 1px solid rgba(90, 200, 255, .25); }
.dh-icon :deep(svg) { width: 20px; height: 20px; fill: none; stroke: #6fd0ff; stroke-width: 1.6; stroke-linecap: round; stroke-linejoin: round; }
.dh-title { display: flex; flex-direction: column; gap: 3px; flex: 1; }
.dh-title b { font-size: 16px; letter-spacing: .05em; color: #eaf6ff; }
.dh-title i { font-style: normal; font-size: 10.5px; letter-spacing: .08em; color: #6d8bab; }
.dh-close {
  width: 38px; height: 38px; flex-shrink: 0; position: relative; z-index: 2;
  margin-left: auto; padding: 0;                 /* 覆盖全局 button padding:6px 14px，否则 ✕ 被挤出居中且不点中 */
  display: flex; align-items: center; justify-content: center; line-height: 1;
  border-radius: 9px; cursor: pointer; font-size: 17px; font-weight: 600;
  color: #b9d6f0; background: rgba(30, 62, 96, .7); border: 1px solid rgba(110, 190, 245, .4);
  transition: all .18s;
}
.dh-close:hover { color: #fff; background: rgba(220, 80, 90, .55); border-color: rgba(255, 130, 140, .8); transform: scale(1.06); }
.drawer-body { flex: 1; min-height: 0; overflow: hidden; display: flex; flex-direction: column; }

/* 抽屉内组件使用全局 --var 变量，这里补充深色玻璃背景适配 */
.drawer-body :deep(.graph-wrap), .drawer-body :deep(.manage),
.drawer-body :deep(.panel) { flex: 1; min-height: 0; }

/* 抽屉内全局按钮统一为全息玻璃风格（GraphView/ManageView 使用全局 button） */
.drawer-body :deep(button) {
  background: rgba(30, 78, 122, .38);
  border: 1px solid rgba(90, 190, 255, .35);
  color: #cfe8ff;
  border-radius: 6px;
}
.drawer-body :deep(button:hover) { background: rgba(40, 110, 170, .6); border-color: rgba(90, 210, 255, .7); color: #fff; }
.drawer-body :deep(button.primary) { background: linear-gradient(135deg, #1e78be, #14508c); border-color: rgba(90, 200, 255, .7); color: #fff; }
.drawer-body :deep(input), .drawer-body :deep(select), .drawer-body :deep(textarea) {
  background: rgba(6, 16, 30, .7);
  border: 1px solid rgba(90, 170, 235, .28);
  color: #dcefff;
}
.drawer-body :deep(input:focus), .drawer-body :deep(select:focus), .drawer-body :deep(textarea:focus) { border-color: rgba(90, 200, 255, .6); }

/* 过渡 */
.drawer-enter-active, .drawer-leave-active { transition: transform .32s cubic-bezier(.22,.61,.36,1); }
.drawer-enter-from, .drawer-leave-to { transform: translateX(100%); }
.mask-enter-active, .mask-leave-active { transition: opacity .3s; }
.mask-enter-from, .mask-leave-to { opacity: 0; }

/* ===== 响应式：手机 ===== */
@media (max-width: 768px) {
  .hud-top { padding: 16px; }
  .brand-text .title { font-size: 14px; letter-spacing: .12em; }
  .brand-text .subtitle { font-size: 9px; }
  .brand-mark { width: 30px; height: 30px; }
  .brand-mark .core { inset: 10px; }
  .ver { display: none; }
  .sys-status .st-label { display: none; }
  .clock { font-size: 10px; margin-left: 0; }

  .rail {
    right: 12px; left: 12px; top: auto; bottom: 12px; transform: none;
    width: auto; flex-direction: row; gap: 7px; overflow-x: auto; padding-bottom: 4px;
    scrollbar-width: none;
  }
  .rail::-webkit-scrollbar { display: none; }
  .rail-cap { display: none; }
  .rail-btn {
    flex: 0 0 auto; width: auto; padding: 9px 11px; gap: 8px;
  }
  .rail-btn:hover, .rail-btn.active { transform: none; }
  .rb-label b { font-size: 11px; }
  .rb-label i, .rb-arrow { display: none; }
  .rb-icon { width: 18px; height: 18px; }
  .rb-icon :deep(svg) { width: 17px; height: 17px; }

  .hud-stats { left: 12px; right: 12px; bottom: 66px; width: auto; padding: 12px 14px; }
  .hs-head { margin-bottom: 9px; font-size: 9px; }
  .hs-val { font-size: 17px; }
  .hs-cell.hero .hs-val { font-size: 22px; }
  .hs-key { font-size: 9px; }
  .hs-key span { display: none; }
  .hud-hint, .hud-legend { display: none; }

  .drawer, .drawer.wide { width: 100%; }
}
</style>
