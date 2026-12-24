<template>
  <div class="graph-wrap">
    <div class="toolbar">
      <span class="hint">记忆为神经元 · <span class="k k-tag">#标签</span> 为突触枢纽 —— 连线越多表示主题越聚焦，节点大小 = 重要性</span>
      <div class="tools">
        <input v-model.trim="keyword" placeholder="节点过滤（内容/标签）…" class="kw" />
        <label class="toggle"><input type="checkbox" v-model="showTagLabel" /> 显示记忆标签</label>
        <button @click="reload">刷新</button>
      </div>
    </div>
    <div ref="chartEl" class="chart" @mousemove="onMove">
      <!-- force-graph 挂载点：它会清空自身容器的 innerHTML，必须与 Vue 管理的 legend/tooltip 隔离 -->
      <div ref="graphEl" class="graph-canvas"></div>
      <div class="legend">
        <span><i style="background:#5b8ff9"></i>语义</span>
        <span><i style="background:#5ad8a6"></i>事件</span>
        <span><i style="background:#9a7bdc"></i>过程</span>
        <span><i style="background:#e8b84b"></i>标签</span>
      </div>
      <div class="tooltip" v-if="tip" :style="tipStyle" v-html="tip"></div>
    </div>

    <transition name="fade">
      <div class="detail" v-if="detail">
        <button class="close" @click="detail = null">✕</button>
        <div class="d-type" :class="detail.type">{{ typeLabel[detail.type] || detail.type }} · {{ detail.user_id }}</div>
        <div class="d-content">{{ detail.content }}</div>
        <div class="d-meta">
          <span>重要性 {{ detail.importance.toFixed(2) }}</span>
          <span>访问 {{ detail.access_count }} 次</span>
          <span>{{ fmtTime(detail.updated_at) }}</span>
        </div>
        <div class="d-tags" v-if="detail.tags && detail.tags.length">
          <span v-for="t in detail.tags" :key="t" class="k">#{{ t }}</span>
        </div>
      </div>
    </transition>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted, watch, nextTick } from 'vue'
import ForceGraph from 'force-graph'
import { getMemories, notifyChanged } from '../api'

const chartEl = ref(null)
const graphEl = ref(null)
const keyword = ref('')
const showTagLabel = ref(false)
const detail = ref(null)
const tip = ref('')
const tipStyle = ref({})
const typeLabel = { semantic: '语义', episodic: '事件', procedural: '过程' }
const typeColor = { semantic: '#5b8ff9', episodic: '#5ad8a6', procedural: '#9a7bdc' }
const TAG_COLOR = '#e8b84b'

let fg = null
let allMems = []
let hoverNode = null
let neighborIds = new Set()
let tagCount = {}
let zoomPending = true
let mouseX = 0, mouseY = 0

// ── 数据构建 ────────────────────────────────────────────
function buildGraph() {
  const kw = keyword.value.toLowerCase()
  const mems = kw
    ? allMems.filter(m =>
        m.content.toLowerCase().includes(kw) ||
        (m.tags || []).some(t => t.toLowerCase().includes(kw)))
    : allMems

  const nodes = []
  const links = []
  tagCount = {}

  for (const m of mems) {
    nodes.push({
      id: m.id,
      name: m.content.length > 14 ? m.content.slice(0, 14) + '…' : m.content,
      kind: 'memory',
      color: typeColor[m.type] || typeColor.semantic,
      // 半径 6~18 → val = (r/nodeRelSize)^2
      val: Math.pow((6 + m.importance * 12) / 4, 2),
      raw: m
    })
    for (const t of m.tags || []) {
      tagCount[t] = (tagCount[t] || 0) + 1
      links.push({ source: m.id, target: 'tag:' + t })
    }
  }
  for (const [t, n] of Object.entries(tagCount)) {
    const r = Math.min(10 + Math.sqrt(n) * 3, 30)
    nodes.push({ id: 'tag:' + t, name: '#' + t, kind: 'tag', color: TAG_COLOR, val: Math.pow(r / 4, 2) })
  }

  zoomPending = true
  fg.graphData({ nodes, links })
}

// ── 悬停高亮 ────────────────────────────────────────────
function isLinkActive(l) {
  if (!hoverNode) return false
  const s = l.source.id || l.source, t = l.target.id || l.target
  return s === hoverNode.id || t === hoverNode.id
}
function linkColorFn(l) {
  if (isLinkActive(l)) return 'rgba(205, 220, 240, .85)'
  return hoverNode ? 'rgba(139, 151, 166, .06)' : 'rgba(139, 151, 166, .25)'
}
function linkWidthFn(l) { return isLinkActive(l) ? 1.6 : 0.8 }
function particlesFn(l) { return isLinkActive(l) ? 4 : 1 }

// ── 节点绘制（发光 + 边框 + 悬停环 + 标签）────────────────
function paintNode(node, ctx, globalScale) {
  const r = Math.sqrt(node.val) * 4
  const dim = hoverNode && hoverNode !== node && !neighborIds.has(node.id)
  ctx.globalAlpha = dim ? 0.15 : 1

  ctx.shadowBlur = node.kind === 'tag' ? 14 : 8
  ctx.shadowColor = node.color
  ctx.beginPath()
  ctx.arc(node.x, node.y, r, 0, 2 * Math.PI)
  ctx.fillStyle = node.color
  ctx.fill()
  ctx.shadowBlur = 0

  ctx.lineWidth = 1
  ctx.strokeStyle = 'rgba(255,255,255,.3)'
  ctx.stroke()

  if (hoverNode === node) {
    ctx.lineWidth = 1.5
    ctx.strokeStyle = '#ffffff'
    ctx.beginPath()
    ctx.arc(node.x, node.y, r + 2.5, 0, 2 * Math.PI)
    ctx.stroke()
  }

  const showLabel = node.kind === 'tag' || showTagLabel.value
  if (showLabel && (!hoverNode || hoverNode === node || neighborIds.has(node.id))) {
    const fontSize = Math.max(10 / globalScale, 3)
    ctx.font = `${fontSize}px Sans-Serif`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'top'
    ctx.fillStyle = node.kind === 'tag' ? TAG_COLOR : '#c3ccd9'
    ctx.fillText(node.name, node.x, node.y + r + 2)
  }
  ctx.globalAlpha = 1
}

// ── 悬停提示 ────────────────────────────────────────────
function onHover(node) {
  hoverNode = node
  if (chartEl.value) chartEl.value.style.cursor = node ? 'pointer' : ''
  neighborIds = new Set()
  if (node) {
    for (const l of fg.graphData().links) {
      const s = l.source.id || l.source, t = l.target.id || l.target
      if (s === node.id) neighborIds.add(t)
      if (t === node.id) neighborIds.add(s)
    }
    if (node.kind === 'tag') {
      tip.value = `<b style="color:${TAG_COLOR}">${escHtml(node.name)}</b><br/>${tagCount[node.name.slice(1)] || 0} 条记忆`
    } else {
      const m = node.raw
      tip.value = `<b style="color:${typeColor[m.type] || typeColor.semantic}">${typeLabel[m.type] || m.type}</b> · ${escHtml(m.user_id)} · 重要度 ${m.importance.toFixed(2)}<br/><span>${escHtml(m.content)}</span>`
    }
  } else {
    tip.value = ''
  }
  // 重新求值粒子/连线样式
  if (fg) fg.linkDirectionalParticles(particlesFn)
  updateTipPos()
}

function onMove(e) {
  if (!chartEl.value) return
  const rect = chartEl.value.getBoundingClientRect()
  mouseX = e.clientX - rect.left
  mouseY = e.clientY - rect.top
  if (tip.value) updateTipPos()
}

function updateTipPos() {
  if (!chartEl.value) return
  const w = chartEl.value.clientWidth
  tipStyle.value = {
    left: Math.min(mouseX + 14, w - 400) + 'px',
    top: (mouseY + 14) + 'px'
  }
}

// ── 交互 ───────────────────────────────────────────────
function onNodeClick(node) {
  if (node.kind === 'memory') {
    detail.value = node.raw
  } else if (node.kind === 'tag') {
    // 点击标签：过滤该标签；再点一次取消过滤
    keyword.value = keyword.value === node.name.slice(1) ? '' : node.name.slice(1)
    detail.value = null
  }
}

function escHtml(s) {
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

function fmtTime(iso) {
  const d = new Date(iso)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

async function reload() {
  const data = await getMemories()
  allMems = data.memories || []
  if (fg) buildGraph()
}

function onChanged() { reload() }

function resize() {
  if (fg && chartEl.value) {
    fg.width(chartEl.value.clientWidth).height(chartEl.value.clientHeight)
  }
}

onMounted(async () => {
  fg = ForceGraph()(graphEl.value)
    .backgroundColor('rgba(0,0,0,0)')
    .nodeRelSize(4)
    .nodeVal('val')
    .nodeColor('color')
    .nodeLabel('') // 关闭原生 title 提示，使用自定义 tooltip
    .nodeCanvasObject(paintNode)
    .linkColor(linkColorFn)
    .linkWidth(linkWidthFn)
    .linkDirectionalParticles(particlesFn)
    .linkDirectionalParticleWidth(1.6)
    .linkDirectionalParticleSpeed(0.005)
    .linkHoverPrecision(4)
    .onNodeHover(onHover)
    .onNodeClick(onNodeClick)
    .onBackgroundClick(() => { detail.value = null })
    .onEngineStop(() => {
      if (zoomPending) {
        zoomPending = false
        fg.zoomToFit(500, 60)
      }
    })
  fg.d3Force('charge').strength(-120)
  fg.d3Force('link').distance(45)
  if (import.meta.env.DEV) window.__fg = fg // 调试用
  resize()
  window.addEventListener('resize', resize)
  window.addEventListener('mem-changed', onChanged)
  await reload()
})

onUnmounted(() => {
  window.removeEventListener('resize', resize)
  window.removeEventListener('mem-changed', onChanged)
  fg && fg._destructor && fg._destructor()
  fg = null
})

watch(keyword, () => nextTick(buildGraph))
</script>

<style scoped>
.graph-wrap { position: relative; flex: 1; display: flex; flex-direction: column; min-height: 0; }
.toolbar {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}
.hint { color: var(--text-dim); font-size: 12px; }
.k { color: var(--amber); }
.tools { margin-left: auto; display: flex; align-items: center; gap: 12px; }
.kw { width: 220px; }
.toggle { color: var(--text-dim); font-size: 12px; display: flex; align-items: center; gap: 5px; cursor: pointer; }
.chart { flex: 1; min-height: 0; position: relative; overflow: hidden; }
.graph-canvas { position: absolute; inset: 0; }

.legend {
  position: absolute;
  left: 14px;
  bottom: 12px;
  display: flex;
  gap: 14px;
  font-size: 12px;
  color: var(--text-dim);
  pointer-events: none;
}
.legend span { display: flex; align-items: center; gap: 5px; }
.legend i { width: 8px; height: 8px; border-radius: 50%; display: inline-block; }

.tooltip {
  position: absolute;
  max-width: 380px;
  background: rgba(17, 22, 29, .95);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 12px;
  font-size: 12px;
  line-height: 1.6;
  color: #d7dee8;
  pointer-events: none;
  z-index: 10;
  word-break: break-all;
}

.detail {
  position: absolute;
  right: 18px;
  top: 60px;
  width: 380px;
  max-height: 60%;
  overflow: auto;
  background: rgba(17, 22, 29, .97);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 16px;
  box-shadow: 0 8px 32px rgba(0, 0, 0, .5);
}
.close {
  position: absolute;
  right: 10px;
  top: 10px;
  border: none;
  background: none;
  color: var(--text-dim);
  padding: 2px 6px;
}
.d-type { font-size: 12px; color: var(--text-dim); margin-bottom: 8px; }
.d-type.semantic { color: var(--accent); }
.d-type.episodic { color: var(--green); }
.d-type.procedural { color: var(--purple); }
.d-content { font-size: 13px; line-height: 1.7; white-space: pre-wrap; word-break: break-all; }
.d-meta { display: flex; gap: 14px; margin-top: 12px; font-size: 12px; color: var(--text-dim); }
.d-tags { margin-top: 8px; display: flex; flex-wrap: wrap; gap: 6px; }
.d-tags .k {
  font-size: 11px;
  background: rgba(232, 184, 75, .1);
  border: 1px solid rgba(232, 184, 75, .35);
  border-radius: 4px;
  padding: 1px 6px;
}
.fade-enter-active, .fade-leave-active { transition: opacity .18s; }
.fade-enter-from, .fade-leave-to { opacity: 0; }

/* ===== 手机布局 ===== */
@media (max-width: 768px) {
  .toolbar { flex-direction: column; align-items: stretch; gap: 8px; padding: 10px 12px; }
  .hint { font-size: 11px; line-height: 1.5; }
  .tools { margin-left: 0; gap: 10px; }
  .kw { flex: 1; min-width: 0; width: auto; }
  .toggle { white-space: nowrap; }
  .tools button { white-space: nowrap; }

  .legend { left: 10px; bottom: 10px; gap: 10px; font-size: 11px; }

  /* 详情面板 → 底部弹出卡片 */
  .detail {
    right: 0;
    left: 0;
    top: auto;
    bottom: 0;
    width: 100%;
    max-height: 55vh;
    border-radius: 14px 14px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding: 16px 16px calc(16px + env(safe-area-inset-bottom, 0px));
    box-shadow: 0 -8px 32px rgba(0, 0, 0, .55);
    animation: slide-up .22s ease-out;
  }
  .close { top: 8px; right: 8px; padding: 6px 10px; font-size: 16px; }
  .d-content { font-size: 14px; }
  .d-meta { flex-wrap: wrap; gap: 8px 14px; }
}
@keyframes slide-up { from { transform: translateY(60px); opacity: 0; } to { transform: none; opacity: 1; } }
</style>
