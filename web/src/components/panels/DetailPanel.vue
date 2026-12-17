<template>
  <div class="panel detail">
    <div class="panel-scroll" v-if="memory">
      <div class="d-kind" :class="memory.type">
        <span class="dk-dot"></span>{{ typeLabel[memory.type] || memory.type }}
        <span class="dk-id">{{ memory.id }}</span>
      </div>
      <div class="d-content">{{ memory.content }}</div>

      <div class="d-tags" v-if="memory.tags?.length">
        <span v-for="t in memory.tags" :key="t" class="tag">#{{ t }}</span>
      </div>

      <div class="d-grid">
        <div class="d-cell"><span>重要性</span><b>{{ (memory.importance || 0).toFixed(2) }}</b>
          <div class="imp-track"><div class="imp-bar" :style="{ width: (memory.importance || 0) * 100 + '%' }"></div></div>
        </div>
        <div class="d-cell"><span>访问次数</span><b>{{ memory.access_count || 0 }}</b></div>
        <div class="d-cell"><span>归属用户</span><b>{{ memory.user_id }}</b></div>
        <div class="d-cell"><span>来源</span><b>{{ memory.source || '—' }}</b></div>
      </div>

      <div class="sec-title">时间信息 <i>TIMELINE</i></div>
      <div class="timeline">
        <div class="tl-row"><span>创建时间</span><b>{{ fmtTime(memory.created_at) }}</b></div>
        <div class="tl-row"><span>更新时间</span><b>{{ fmtTime(memory.updated_at) }}</b></div>
      </div>

      <div class="empty-hint">点击「编辑记忆」可在记忆矩阵中完整修改此条记忆。</div>
    </div>
    <div class="panel-scroll" v-else>
      <div class="loading">未选择记忆</div>
    </div>
    <div class="panel-foot">
      <button class="pbtn" @click="$emit('close')">关闭</button>
      <button class="pbtn primary" @click="editInMatrix">在记忆矩阵中编辑 →</button>
    </div>
  </div>
</template>

<script setup>
import { onMounted } from 'vue'

const props = defineProps({ memory: { type: Object, default: null } })
const emit = defineEmits(['close', 'edit'])
const typeLabel = { semantic: '语义记忆', episodic: '事件记忆', procedural: '过程记忆' }

function fmtTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  const p = n => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
function editInMatrix() { emit('edit', props.memory) }
onMounted(() => { /* 只读展示，编辑走记忆矩阵 */ })
</script>

<style scoped>
.panel { display: flex; flex-direction: column; height: 100%; }
.panel-scroll { flex: 1; overflow-y: auto; padding: 24px; }
.d-kind { display: flex; align-items: center; gap: 8px; font-size: 12px; letter-spacing: .08em; margin-bottom: 16px; }
.d-kind.semantic { color: #35d0ff; } .d-kind.episodic { color: #ff9d5c; } .d-kind.procedural { color: #b98cff; }
.dk-dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; box-shadow: 0 0 8px currentColor; }
.dk-id { margin-left: auto; font-size: 10px; color: #4c6a88; font-family: monospace; letter-spacing: 0; }
.d-content { font-size: 14px; line-height: 1.8; color: #e6f2ff; white-space: pre-wrap; word-break: break-word; padding: 18px; border: 1px solid rgba(90, 170, 235, .18); border-radius: 10px; background: rgba(16, 34, 58, .35); }
.d-tags { display: flex; flex-wrap: wrap; gap: 7px; margin-top: 16px; }
.tag { font-size: 11px; color: #ffd36e; padding: 3px 10px; border: 1px solid rgba(255, 211, 110, .35); border-radius: 5px; background: rgba(255, 211, 110, .07); }
.d-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 12px; margin-top: 22px; }
.d-cell { padding: 14px; border: 1px solid rgba(90, 170, 235, .16); border-radius: 9px; background: rgba(16, 34, 58, .3); display: flex; flex-direction: column; gap: 6px; }
.d-cell span { font-size: 10px; color: #6d8bab; letter-spacing: .06em; }
.d-cell b { font-size: 15px; color: #cfe4f7; font-variant-numeric: tabular-nums; }
.imp-track { height: 4px; border-radius: 2px; background: rgba(90, 170, 235, .12); overflow: hidden; margin-top: 2px; }
.imp-bar { height: 100%; background: linear-gradient(90deg, #2d8fd8, #35d0ff); border-radius: 2px; }
.sec-title { font-size: 12px; color: #b8d4ee; letter-spacing: .06em; margin: 24px 0 12px; padding-bottom: 8px; border-bottom: 1px solid rgba(90, 170, 235, .16); }
.sec-title i { font-style: normal; float: right; font-size: 9px; letter-spacing: .16em; color: #5f82a4; }
.timeline { border: 1px solid rgba(90, 170, 235, .16); border-radius: 9px; overflow: hidden; }
.tl-row { display: flex; padding: 11px 14px; font-size: 12px; border-bottom: 1px solid rgba(90, 170, 235, .1); }
.tl-row:last-child { border-bottom: none; }
.tl-row span { width: 90px; color: #6d8bab; }
.tl-row b { color: #b8d4ee; font-weight: 500; font-variant-numeric: tabular-nums; }
.empty-hint { margin-top: 20px; font-size: 11px; color: #587797; text-align: center; line-height: 1.6; }
.loading { padding: 40px 0; text-align: center; color: #6d8bab; }
.panel-foot { flex-shrink: 0; display: flex; align-items: center; justify-content: flex-end; gap: 10px; padding: 13px 24px; border-top: 1px solid rgba(90, 170, 235, .16); }
.pbtn { cursor: pointer; font-family: inherit; font-size: 12px; padding: 7px 16px; color: #bfe8ff; background: rgba(30, 80, 125, .4); border: 1px solid rgba(90, 190, 255, .4); border-radius: 6px; }
.pbtn:hover { background: rgba(40, 110, 170, .55); }
.pbtn.primary { background: linear-gradient(135deg, rgba(30, 120, 190, .7), rgba(20, 80, 140, .7)); border-color: rgba(90, 200, 255, .6); }
</style>
