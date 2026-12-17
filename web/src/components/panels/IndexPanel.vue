<template>
  <div class="panel index">
    <div class="panel-scroll">
      <div class="p-intro">
        <h3>锚点索引生成 <span>ANCHOR INDEX</span></h3>
        <p>按重要性选取 Top-N 记忆生成短索引区块。将其贴入客户端本地记忆文件（如 MEMORY.md）顶部，让锚点关键词常驻每个会话上下文——短记忆索引即答案，长记忆用 MCP 工具取详情（Letta core memory 模式）。</p>
      </div>

      <div class="idx-ctrl">
        <label>Top-N 数量</label>
        <input type="range" v-model.number="limit" min="5" max="60" step="5" />
        <b>{{ limit }}</b>
        <button class="pbtn" @click="gen" :disabled="loading">{{ loading ? '生成中…' : '重新生成' }}</button>
      </div>

      <div v-if="loading" class="loading">正在生成…</div>
      <template v-else-if="block !== null">
        <div class="idx-meta">已生成 {{ count }} 条锚点 · {{ block.length }} 字符</div>
        <textarea class="idx-area" readonly :value="block"></textarea>
      </template>
      <div v-else class="loading">点击「重新生成」创建锚点索引</div>
    </div>
    <div class="panel-foot">
      <span class="ok" v-if="copied">✓ 已复制到剪贴板</span>
      <span class="dim" v-else>覆盖客户端本地记忆文件的顶部区块</span>
      <button class="pbtn" @click="copy" :disabled="block === null">复制全部</button>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { getIndex } from '../../api'

const limit = ref(20)
const block = ref(null)
const count = ref(0)
const loading = ref(false)
const copied = ref(false)

async function gen() {
  loading.value = true
  copied.value = false
  try {
    const data = await getIndex(limit.value)
    block.value = data.block
    count.value = data.count
  } catch (e) {
    block.value = '生成失败：' + e.message
  } finally {
    loading.value = false
  }
}
async function copy() {
  if (block.value === null) return
  try {
    await navigator.clipboard.writeText(block.value)
  } catch {
    const ta = document.querySelector('.idx-area')
    ta && ta.select()
    document.execCommand('copy')
  }
  copied.value = true
}
onMounted(gen)
</script>

<style scoped>
.panel { display: flex; flex-direction: column; height: 100%; }
.panel-scroll { flex: 1; overflow-y: auto; padding: 22px 24px; }
.p-intro h3 { font-size: 16px; color: #eaf6ff; letter-spacing: .05em; margin-bottom: 8px; }
.p-intro h3 span { font-size: 10px; letter-spacing: .14em; color: #5f82a4; font-weight: 400; margin-left: 8px; }
.p-intro p { font-size: 12px; line-height: 1.7; color: #8aa9c6; }
.idx-ctrl { display: flex; align-items: center; gap: 12px; margin: 20px 0 14px; padding: 12px 14px; border: 1px solid rgba(90, 170, 235, .18); border-radius: 9px; background: rgba(16, 34, 58, .35); }
.idx-ctrl label { font-size: 12px; color: #8aa9c6; white-space: nowrap; }
.idx-ctrl input[type=range] { flex: 1; accent-color: #35d0ff; padding: 0; }
.idx-ctrl b { font-size: 14px; color: #bfe8ff; width: 28px; text-align: center; font-variant-numeric: tabular-nums; }
.pbtn { cursor: pointer; font-family: inherit; font-size: 12px; padding: 6px 15px; color: #bfe8ff; background: rgba(30, 80, 125, .4); border: 1px solid rgba(90, 190, 255, .4); border-radius: 6px; white-space: nowrap; }
.pbtn:hover { background: rgba(40, 110, 170, .55); }
.pbtn:disabled { opacity: .5; cursor: not-allowed; }
.idx-meta { font-size: 11px; color: #6d8bab; margin-bottom: 8px; }
.idx-area { width: 100%; height: 420px; resize: vertical; background: rgba(6, 16, 30, .7); color: #b8d8f2; border: 1px solid rgba(90, 170, 235, .22); border-radius: 8px; padding: 14px; font-family: Consolas, 'Courier New', monospace; font-size: 12px; line-height: 1.65; outline: none; }
.idx-area:focus { border-color: rgba(90, 200, 255, .5); }
.loading { padding: 36px 0; text-align: center; color: #6d8bab; font-size: 13px; }
.panel-foot { flex-shrink: 0; display: flex; align-items: center; gap: 12px; padding: 13px 24px; border-top: 1px solid rgba(90, 170, 235, .16); }
.panel-foot .dim { font-size: 10.5px; color: #587797; flex: 1; }
.ok { color: #4dffa8; font-size: 12px; flex: 1; }
</style>
