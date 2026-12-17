<template>
  <div class="panel system">
    <div class="panel-scroll">
      <div class="p-intro">
        <h3>系统设置 <span>SYSTEM CONSOLE</span></h3>
        <p>记忆中枢运行状态、数据持久化与服务信息。</p>
      </div>

      <!-- 服务状态 -->
      <div class="sec-title">运行状态 <i>STATUS</i></div>
      <div class="status-grid" v-if="stats">
        <div class="st-card"><span class="st-ico">◈</span><div><b>{{ stats.total ?? 0 }}</b><i>记忆总数</i></div></div>
        <div class="st-card"><span class="st-ico">◎</span><div><b>{{ stats.index_terms || 0 }}</b><i>索引词</i></div></div>
        <div class="st-card"><span class="st-ico">◉</span><div><b>{{ Object.keys(stats.by_user || {}).length }}</b><i>命名空间</i></div></div>
        <div class="st-card ok"><span class="st-ico">✓</span><div><b>ONLINE</b><i>服务在线</i></div></div>
      </div>

      <!-- 类型分布 -->
      <div class="sec-title">记忆类型分布 <i>DISTRIBUTION</i></div>
      <div class="dist" v-if="stats">
        <div v-for="d in dist" :key="d.key" class="dist-row">
          <span class="dist-name" :style="{ color: d.color }">{{ d.name }}</span>
          <div class="dist-track"><div class="dist-bar" :style="{ width: d.pct + '%', background: d.color }"></div></div>
          <span class="dist-num">{{ d.val }}</span>
        </div>
      </div>

      <!-- 快照 -->
      <div class="sec-title">数据持久化 <i>PERSISTENCE</i></div>
      <div class="snapshot-box">
        <div class="snap-info">
          <b>落盘快照</b>
          <p>将当前内存中的记忆原子写入 snapshot 文件。WAL 持续记录每次变更，快照用于加速冷启动恢复。</p>
        </div>
        <button class="pbtn primary" @click="doSnap" :disabled="snapping">
          {{ snapping ? '快照中…' : '立即快照' }}
        </button>
      </div>
      <div class="snap-msg" :class="snapMsgType" v-if="snapMsg">{{ snapMsg }}</div>

      <!-- 服务信息 -->
      <div class="sec-title">服务信息 <i>ABOUT</i></div>
      <div class="about">
        <div class="ab-row"><span>服务名称</span><b>Global AI Memory · 全局共享记忆系统</b></div>
        <div class="ab-row"><span>服务端</span><b>Go + Gin · WAL + Snapshot 持久化</b></div>
        <div class="ab-row"><span>访问协议</span><b>MCP (Streamable HTTP) · REST · Dashboard</b></div>
        <div class="ab-row"><span>可视化</span><b>WebGL 全息神经元控制台</b></div>
        <div class="ab-row"><span>面板版本</span><b>Console v1.2.0</b></div>
      </div>
    </div>
    <div class="panel-foot">
      <span class="dim">仅可信内网访问 · Dashboard API 免认证</span>
      <button class="pbtn" @click="load">刷新状态</button>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { getStats, doSnapshot, notifyChanged } from '../../api'

const stats = ref(null)
const snapping = ref(false)
const snapMsg = ref('')
const snapMsgType = ref('')

const dist = computed(() => {
  const s = stats.value
  if (!s) return []
  const bt = s.by_type || {}
  const total = s.total || 1
  return [
    { key: 'semantic', name: '语义', val: bt.semantic || 0, color: '#35d0ff' },
    { key: 'episodic', name: '事件', val: bt.episodic || 0, color: '#ff9d5c' },
    { key: 'procedural', name: '过程', val: bt.procedural || 0, color: '#b98cff' }
  ].map(d => ({ ...d, pct: Math.round((d.val / total) * 100) }))
})

async function load() {
  try { stats.value = await getStats() } catch { /* ignore */ }
}
async function doSnap() {
  snapping.value = true
  snapMsg.value = ''
  try {
    await doSnapshot()
    snapMsg.value = '✓ 快照已生成，数据已安全落盘'
    snapMsgType.value = 'ok'
    notifyChanged()
  } catch (e) {
    snapMsg.value = '快照失败：' + e.message
    snapMsgType.value = 'err'
  } finally {
    snapping.value = false
  }
}
onMounted(load)
</script>

<style scoped>
.panel { display: flex; flex-direction: column; height: 100%; }
.panel-scroll { flex: 1; overflow-y: auto; padding: 22px 24px; }
.p-intro h3 { font-size: 16px; color: #eaf6ff; letter-spacing: .05em; margin-bottom: 8px; }
.p-intro h3 span { font-size: 10px; letter-spacing: .14em; color: #5f82a4; font-weight: 400; margin-left: 8px; }
.p-intro p { font-size: 12px; line-height: 1.7; color: #8aa9c6; }
.sec-title { font-size: 12px; color: #b8d4ee; letter-spacing: .06em; margin: 24px 0 12px; padding-bottom: 8px; border-bottom: 1px solid rgba(90, 170, 235, .16); }
.sec-title i { font-style: normal; float: right; font-size: 9px; letter-spacing: .16em; color: #5f82a4; }
.status-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 10px; }
.st-card { display: flex; align-items: center; gap: 12px; padding: 14px; border: 1px solid rgba(90, 170, 235, .18); border-radius: 9px; background: rgba(16, 34, 58, .35); }
.st-ico { font-size: 22px; color: #35d0ff; width: 30px; text-align: center; }
.st-card div { display: flex; flex-direction: column; gap: 3px; }
.st-card b { font-size: 18px; color: #dcefff; font-variant-numeric: tabular-nums; }
.st-card i { font-style: normal; font-size: 11px; color: #7597b6; }
.st-card.ok .st-ico, .st-card.ok b { color: #4dffa8; }
.dist { display: flex; flex-direction: column; gap: 12px; }
.dist-row { display: flex; align-items: center; gap: 12px; }
.dist-name { width: 36px; font-size: 12px; }
.dist-track { flex: 1; height: 8px; border-radius: 4px; background: rgba(90, 170, 235, .1); overflow: hidden; }
.dist-bar { height: 100%; border-radius: 4px; transition: width .4s; box-shadow: 0 0 10px currentColor; }
.dist-num { width: 36px; text-align: right; font-size: 12px; color: #b8d4ee; font-variant-numeric: tabular-nums; }
.snapshot-box { display: flex; align-items: center; gap: 16px; padding: 16px; border: 1px solid rgba(90, 170, 235, .18); border-radius: 9px; background: rgba(16, 34, 58, .35); }
.snap-info { flex: 1; }
.snap-info b { font-size: 13px; color: #cfe4f7; }
.snap-info p { font-size: 11px; line-height: 1.6; color: #7597b6; margin-top: 5px; }
.pbtn { cursor: pointer; font-family: inherit; font-size: 12px; padding: 8px 16px; color: #bfe8ff; background: rgba(30, 80, 125, .4); border: 1px solid rgba(90, 190, 255, .4); border-radius: 6px; white-space: nowrap; }
.pbtn:hover { background: rgba(40, 110, 170, .55); }
.pbtn.primary { background: linear-gradient(135deg, rgba(30, 120, 190, .7), rgba(20, 80, 140, .7)); border-color: rgba(90, 200, 255, .6); }
.pbtn:disabled { opacity: .5; cursor: not-allowed; }
.snap-msg { margin-top: 10px; font-size: 12px; padding: 8px 12px; border-radius: 6px; }
.snap-msg.ok { color: #4dffa8; background: rgba(77, 255, 168, .08); border: 1px solid rgba(77, 255, 168, .25); }
.snap-msg.err { color: #ff8a90; background: rgba(255, 138, 144, .08); border: 1px solid rgba(255, 138, 144, .25); }
.about { border: 1px solid rgba(90, 170, 235, .16); border-radius: 9px; overflow: hidden; }
.ab-row { display: flex; padding: 10px 14px; font-size: 12px; border-bottom: 1px solid rgba(90, 170, 235, .1); }
.ab-row:last-child { border-bottom: none; }
.ab-row span { width: 90px; color: #6d8bab; flex-shrink: 0; }
.ab-row b { color: #b8d4ee; font-weight: 500; }
.panel-foot { flex-shrink: 0; display: flex; align-items: center; gap: 12px; padding: 13px 24px; border-top: 1px solid rgba(90, 170, 235, .16); }
.panel-foot .dim { font-size: 10.5px; color: #587797; flex: 1; }
</style>
