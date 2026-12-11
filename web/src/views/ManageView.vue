<template>
  <div class="manage">
    <div class="filter-bar">
      <input v-model.trim="q" placeholder="搜索内容…" class="f-q" @input="page = 1" />
      <select v-model="fType" @change="page = 1">
        <option value="">全部类型</option>
        <option value="semantic">语义</option>
        <option value="episodic">事件</option>
        <option value="procedural">过程</option>
      </select>
      <select v-model="fUser" @change="page = 1">
        <option value="">全部用户</option>
        <option v-for="u in users" :key="u" :value="u">{{ u }}</option>
      </select>
      <input v-model.trim="fTag" placeholder="标签过滤…" @input="page = 1" />
      <span class="count" v-if="filtered.length">{{ filtered.length }} 条 / {{ totalPages }} 页</span>
      <div class="spacer"></div>
      <div class="actions">
        <button @click="openQueryStats">检索质量</button>
        <button @click="genIndex">锚点索引</button>
        <button @click="snapshot" :disabled="snapping">{{ snapping ? '快照中…' : '落盘快照' }}</button>
        <button class="primary" @click="openCreate">＋ 新增</button>
      </div>
    </div>

    <!-- 手机卡片列表（<768px） -->
    <div class="cards">
      <div class="card" v-if="loading">加载中…</div>
      <div class="card empty" v-else-if="!pagedList.length">无匹配记忆</div>
      <template v-else>
        <div class="card" v-for="m in pagedList" :key="m.id" @click="openEdit(m)">
          <div class="card-top">
            <span class="type" :class="m.type">{{ typeLabel[m.type] || m.type }}</span>
            <span class="dim">{{ fmtTime(m.updated_at) }} · {{ m.user_id }}</span>
          </div>
          <div class="c-content">{{ m.content }}</div>
          <div class="c-tags"><span v-for="t in m.tags.slice(0, 4)" :key="t" class="k">#{{ t }}</span><span v-if="m.tags.length > 4" class="k">+{{ m.tags.length - 4 }}</span></div>
          <div class="c-foot">
            <div class="imp"><div class="bar" :style="{ width: (m.importance * 100) + '%' }"></div></div>
            <span class="dim imp-n">{{ m.importance.toFixed(2) }}</span>
            <div class="spacer"></div>
            <button class="mini" @click.stop="openEdit(m)">编辑</button>
            <button class="mini danger" @click.stop="remove(m)">删除</button>
          </div>
        </div>
      </template>
    </div>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th style="width:130px">更新时间</th>
            <th style="width:70px">类型</th>
            <th style="width:80px">用户</th>
            <th>内容</th>
            <th style="width:110px">标签</th>
            <th style="width:90px">重要性</th>
            <th style="width:55px">访问</th>
            <th style="width:110px">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading"><td colspan="8" class="empty">加载中…</td></tr>
          <tr v-else-if="!pagedList.length"><td colspan="8" class="empty">无匹配记忆</td></tr>
          <template v-else>
            <tr v-for="m in pagedList" :key="m.id">
              <td class="dim">{{ fmtTime(m.updated_at) }}</td>
              <td><span class="type" :class="m.type">{{ typeLabel[m.type] || m.type }}</span></td>
              <td class="dim">{{ m.user_id }}</td>
              <td class="content" :title="m.content">{{ m.content }}</td>
              <td class="tags"><span v-for="t in m.tags" :key="t" class="k">#{{ t }}</span></td>
              <td>
                <div class="imp"><div class="bar" :style="{ width: (m.importance * 100) + '%' }"></div></div>
                <span class="dim imp-n">{{ m.importance.toFixed(2) }}</span>
              </td>
              <td class="dim">{{ m.access_count }}</td>
              <td class="ops">
                <button class="mini" @click="openEdit(m)">编辑</button>
                <button class="mini danger" @click="remove(m)">删除</button>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

    <div class="pager" v-if="totalPages > 1">
      <button :disabled="page <= 1" @click="page--">‹ 上一页</button>
      <span>{{ page }} / {{ totalPages }}</span>
      <button :disabled="page >= totalPages" @click="page++">下一页 ›</button>
    </div>

    <div class="mask" v-if="qs" @click.self="qs = null">
      <div class="dialog qs-dialog">
        <h3>检索质量（词法命中率）</h3>
        <div class="qs-grid">
          <div class="qs-item"><b>{{ qs.total }}</b><span>总查询</span></div>
          <div class="qs-item hit"><b>{{ pct(qs.hit_rate) }}<i>%</i></b><span>命中 {{ qs.hits }}</span></div>
          <div class="qs-item low"><b>{{ pct(qs.low_rate) }}<i>%</i></b><span>低分 {{ qs.low }}</span></div>
          <div class="qs-item empty"><b>{{ pct(qs.empty_rate) }}<i>%</i></b><span>空结果 {{ qs.empty }}</span></div>
        </div>
        <p class="index-tip">
          空结果 = 无任何召回；低分 = Top1 词法相关度 &lt; 0.2（同义词/语义 miss 的典型信号）。
          若两者合计持续 &gt;15%，且抽查下方清单确认多数「有答案但没召回」，即达到引入向量检索（v2）的量化标准。
        </p>
        <div class="qs-bars" v-if="qs.days && qs.days.length">
          <div v-for="d in qs.days" :key="d.date" class="qs-day"
            :title="`${d.date}｜命中 ${d.hits} · 低分 ${d.low} · 空 ${d.empty}`">
            <div class="qs-col">
              <div v-if="d.empty" class="seg s-empty" :style="{ height: segH(d, 'empty') }"></div>
              <div v-if="d.low" class="seg s-low" :style="{ height: segH(d, 'low') }"></div>
              <div v-if="d.hits" class="seg s-hit" :style="{ height: segH(d, 'hits') }"></div>
            </div>
          </div>
        </div>
        <div class="qs-blegend">
          <span><i class="seg s-hit"></i>命中</span>
          <span><i class="seg s-low"></i>低分</span>
          <span><i class="seg s-empty"></i>空结果</span>
        </div>
        <div class="qs-list" v-if="qs.low_queries && qs.low_queries.length">
          <table class="qs-table">
            <thead>
              <tr><th style="width:130px">时间</th><th>查询词</th><th style="width:60px">结果</th><th style="width:70px">词法分</th></tr>
            </thead>
            <tbody>
              <tr v-for="(r, i) in qs.low_queries" :key="i">
                <td class="dim">{{ fmtTime(r.ts) }}</td>
                <td>{{ r.query }}</td>
                <td class="dim">{{ r.n }}</td>
                <td><span class="qtag" :class="r.n === 0 ? 't-empty' : 't-low'">{{ r.n === 0 ? '空' : r.top_text_score.toFixed(2) }}</span></td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="qs-none">暂无低分/空结果查询，词法检索表现良好。</p>
        <div class="foot">
          <span class="dim">仅统计带检索词的查询</span>
          <div class="spacer"></div>
          <button class="primary" @click="qs = null">关闭</button>
        </div>
      </div>
    </div>

    <div class="mask" v-if="indexBlock !== null" @click.self="indexBlock = null">
      <div class="dialog index-dialog">
        <h3>远程记忆锚点索引</h3>
        <p class="index-tip">
          将下方区块复制进客户端本地记忆文件（如 WorkBuddy 用户级 MEMORY.md）顶部。
          锚点关键词直接常驻每个会话上下文，解决 LLM 冷启动不主动检索的问题；短记忆索引即答案，长记忆用 mcp memory_search 取详情。
        </p>
        <textarea class="index-area" readonly :value="indexBlock"></textarea>
        <div class="foot">
          <span class="ok" v-if="copied">✓ 已复制到剪贴板</span>
          <div class="spacer"></div>
          <button @click="indexBlock = null">关闭</button>
          <button class="primary" @click="copyIndex">复制全部</button>
        </div>
      </div>
    </div>

    <div class="mask" v-if="dialog" @click.self="dialog = false">
      <div class="dialog">
        <h3>{{ form.id ? '编辑记忆' : '新增记忆' }}</h3>
        <div class="row">
          <span class="lb">内容</span>
          <textarea v-model="form.content" rows="5" placeholder="记忆内容（必填）"></textarea>
        </div>
        <div class="row3">
          <div><span class="lb">类型</span>
            <select v-model="form.type">
              <option value="semantic">语义（事实/偏好）</option>
              <option value="episodic">事件（进展/历史）</option>
              <option value="procedural">过程（方法/经验）</option>
            </select>
          </div>
          <div><span class="lb">归属用户</span>
            <input v-model.trim="form.user_id" list="user-list" placeholder="user" />
            <datalist id="user-list"><option v-for="u in users" :key="u" :value="u" /></datalist>
          </div>
          <div><span class="lb">重要性</span>
            <div class="imp-edit">
              <input type="range" v-model.number="form.importance" min="0" max="1" step="0.05" />
              <b>{{ form.importance.toFixed(2) }}</b>
            </div>
          </div>
        </div>
        <div class="row">
          <span class="lb">标签</span>
          <input v-model.trim="form.tagsStr" placeholder="逗号分隔，如: deploy, nas" />
        </div>
        <div class="foot">
          <span class="err" v-if="formErr">{{ formErr }}</span>
          <div class="spacer"></div>
          <button @click="dialog = false">取消</button>
          <button class="primary" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { getMemories, createMemory, updateMemory, deleteMemory, doSnapshot, getIndex, getQueryStats, notifyChanged } from '../api'

const typeLabel = { semantic: '语义', episodic: '事件', procedural: '过程' }

const memories = ref([])
const users = ref([])
const loading = ref(false)
const q = ref('')
const fType = ref('')
const fUser = ref('')
const fTag = ref('')
const page = ref(1)
const pageSize = 20

const dialog = ref(false)
const indexBlock = ref(null)
const qs = ref(null)
const copied = ref(false)
const saving = ref(false)
const formErr = ref('')
const snapping = ref(false)
const emptyForm = () => ({ id: '', content: '', type: 'semantic', user_id: '', tagsStr: '', importance: 0.7 })
const form = ref(emptyForm())

const filtered = computed(() => {
  const kw = q.value.toLowerCase()
  return memories.value.filter(m => {
    if (fType.value && m.type !== fType.value) return false
    if (fUser.value && m.user_id !== fUser.value) return false
    if (fTag.value && !(m.tags || []).some(t => t.includes(fTag.value))) return false
    if (kw && !m.content.toLowerCase().includes(kw) && !(m.tags || []).some(t => t.toLowerCase().includes(kw))) return false
    return true
  })
})
const totalPages = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize)))
const pagedList = computed(() => {
  const start = (page.value - 1) * pageSize
  return filtered.value.slice(start, start + pageSize)
})

async function reload() {
  loading.value = true
  try {
    const data = await getMemories()
    memories.value = data.memories || []
    users.value = data.users || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { ...emptyForm(), user_id: users.value[0] || '' }
  formErr.value = ''
  dialog.value = true
}

function openEdit(m) {
  form.value = {
    id: m.id,
    content: m.content,
    type: m.type,
    user_id: m.user_id,
    tagsStr: (m.tags || []).join(', '),
    importance: m.importance
  }
  formErr.value = ''
  dialog.value = true
}

async function save() {
  if (!form.value.content.trim()) { formErr.value = '内容不能为空'; return }
  saving.value = true
  formErr.value = ''
  try {
    const body = {
      content: form.value.content.trim(),
      type: form.value.type,
      user_id: form.value.user_id.trim(),
      tags: form.value.tagsStr.split(/[,，]/).map(s => s.trim()).filter(Boolean),
      importance: form.value.importance
    }
    if (form.value.id) await updateMemory(form.value.id, body)
    else await createMemory(body)
    dialog.value = false
    await reload()
    notifyChanged()
  } catch (e) {
    formErr.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(m) {
  const preview = m.content.length > 40 ? m.content.slice(0, 40) + '…' : m.content
  if (!confirm(`确定删除这条记忆？\n\n「${preview}」\n\n删除后立即落盘，不可恢复。`)) return
  await deleteMemory(m.id)
  await reload()
  notifyChanged()
}

async function snapshot() {
  snapping.value = true
  try {
    await doSnapshot()
    await reload()
  } catch (e) {
    alert('快照失败: ' + e.message)
  } finally {
    snapping.value = false
  }
}

function fmtTime(iso) {
  const d = new Date(iso)
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

async function genIndex() {
  try {
    const data = await getIndex()
    indexBlock.value = data.block
    copied.value = false
  } catch (e) {
    alert('生成索引失败: ' + e.message)
  }
}

const maxDayTotal = computed(() => {
  if (!qs.value || !qs.value.days) return 1
  return Math.max(1, ...qs.value.days.map(d => d.total))
})
const pct = v => Math.round((v || 0) * 100)
function segH(d, key) {
  if (!d[key]) return '0px'
  return Math.max(2, Math.round((d[key] / maxDayTotal.value) * 44)) + 'px'
}

async function openQueryStats() {
  try {
    qs.value = await getQueryStats()
  } catch (e) {
    alert('获取检索质量失败: ' + e.message)
  }
}

async function copyIndex() {
  try {
    await navigator.clipboard.writeText(indexBlock.value)
    copied.value = true
  } catch {
    const ta = document.querySelector('.index-area')
    ta && ta.select()
    document.execCommand('copy')
    copied.value = true
  }
}

onMounted(reload)
</script>

<style scoped>
.manage { flex: 1; display: flex; flex-direction: column; min-height: 0; }
.filter-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}
.f-q { width: 200px; }
.count { color: var(--text-dim); font-size: 12px; white-space: nowrap; }
.spacer { flex: 1; }

.table-wrap { flex: 1; overflow: auto; min-height: 0; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th {
  position: sticky;
  top: 0;
  background: var(--bg-soft);
  color: var(--text-dim);
  font-weight: 500;
  text-align: left;
  padding: 9px 12px;
  border-bottom: 1px solid var(--border);
  white-space: nowrap;
  z-index: 1;
}
td { padding: 8px 12px; border-bottom: 1px solid #1a212b; vertical-align: top; }
tr:hover td { background: rgba(91, 143, 249, .04); }
.dim { color: var(--text-dim); }
.empty { text-align: center; color: var(--text-dim); padding: 40px 0; }

.content { max-width: 480px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.type {
  font-size: 12px;
  border-radius: 4px;
  padding: 1px 8px;
  border: 1px solid;
}
.type.semantic { color: var(--accent); border-color: rgba(91, 143, 249, .5); }
.type.episodic { color: var(--green); border-color: rgba(90, 216, 166, .5); }
.type.procedural { color: var(--purple); border-color: rgba(154, 123, 220, .5); }

.tags { display: flex; flex-wrap: wrap; gap: 4px; }
.k { color: var(--amber); font-size: 12px; }

.imp { width: 60px; height: 5px; border-radius: 3px; background: #232c38; overflow: hidden; }
.imp .bar { height: 100%; background: linear-gradient(90deg, #3a6fd8, var(--accent)); }
.imp-n { font-size: 11px; }

button.mini { padding: 3px 10px; font-size: 12px; margin-right: 4px; }

.pager {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
  padding: 10px;
  border-top: 1px solid var(--border);
  color: var(--text-dim);
  font-size: 13px;
  flex-shrink: 0;
}

.mask {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, .55);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
}
.dialog {
  width: 620px;
  max-width: 92vw;
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 22px;
}
.dialog h3 { font-size: 15px; font-weight: 600; margin-bottom: 16px; }
.row { display: flex; gap: 12px; margin-bottom: 14px; align-items: flex-start; }
.row3 { display: grid; grid-template-columns: 1.2fr 1fr 1fr; gap: 12px; margin-bottom: 14px; }
.lb { display: block; color: var(--text-dim); font-size: 12px; margin-bottom: 5px; }
.row textarea, .row3 input, .row3 select, .row input { width: 100%; }
.row3 .imp-edit { display: flex; align-items: center; gap: 8px; }
.row3 input[type=range] { padding: 0; accent-color: var(--accent); }
.foot { display: flex; align-items: center; gap: 10px; margin-top: 4px; }
.err { color: var(--red); font-size: 12px; }

/* 手机卡片样式 */
.cards { display: none; }

/* ===== 手机布局 ===== */
@media (max-width: 768px) {
  .filter-bar { flex-wrap: wrap; gap: 8px; padding: 10px 12px; }
  .f-q { flex: 1 1 100%; width: auto; }
  .filter-bar select, .filter-bar > input:not(.f-q) { flex: 1; min-width: 0; width: auto; }
  .count { width: 100%; order: 5; }
  .actions { display: flex; gap: 8px; width: 100%; order: 6; flex-wrap: wrap; }
  .actions button { flex: 1; white-space: nowrap; padding: 7px 10px; }
  .actions .primary { flex: 1.4; }

  /* 表格 → 卡片 */
  .table-wrap { display: none; }
  .cards { display: flex; flex-direction: column; flex: 1; overflow-y: auto; min-height: 0; padding: 10px 12px; gap: 10px; }
  .card {
    background: var(--bg-card);
    border: 1px solid var(--border);
    border-left-width: 3px;
    border-radius: 10px;
    padding: 12px;
  }
  .card-top { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; font-size: 12px; }
  .c-content { font-size: 13px; line-height: 1.55; word-break: break-word; display: -webkit-box; -webkit-line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden; }
  .c-tags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 8px; }
  .c-foot { display: flex; align-items: center; gap: 8px; margin-top: 10px; padding-top: 8px; border-top: 1px solid var(--border); }
  .c-foot .imp { flex-shrink: 0; }
  .c-foot .spacer { flex: 1; }

  /* 对话框 → 全屏底部滑入 */
  .mask { align-items: flex-end; }
  .dialog, .qs-dialog {
    width: 100%;
    max-width: 100%;
    max-height: 92vh;
    border-radius: 16px 16px 0 0;
    border-bottom: none;
    padding: 18px 16px calc(18px + env(safe-area-inset-bottom, 0px));
    animation: slide-up .22s ease-out;
  }
  .row3 { grid-template-columns: 1fr; }
  .row { flex-direction: column; }
}
@keyframes slide-up { from { transform: translateY(60px); opacity: 0; } to { transform: none; opacity: 1; } }
.ok { color: var(--green); font-size: 12px; }
.index-dialog { width: 680px; }
.index-tip { color: var(--text-dim); font-size: 12px; line-height: 1.6; margin-bottom: 12px; }
.index-area { width: 100%; height: 340px; resize: vertical; font-family: Consolas, monospace; font-size: 12px; line-height: 1.6; }

.qs-dialog { width: 720px; }
.qs-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin-bottom: 14px; }
.qs-item {
  border: 1px solid var(--border); border-radius: 8px; padding: 10px 14px;
  display: flex; flex-direction: column; gap: 2px;
}
.qs-item b { font-size: 22px; font-weight: 600; }
.qs-item span { color: var(--text-dim); font-size: 12px; }
.qs-item b i { font-style: normal; font-size: 13px; }
.qs-item.hit b { color: var(--green); }
.qs-item.low b { color: var(--amber); }
.qs-item.empty b { color: var(--red); }
.qs-bars { display: flex; align-items: flex-end; gap: 2px; height: 46px; margin-bottom: 6px; }
.qs-day { flex: 1; display: flex; justify-content: center; }
.qs-col { display: flex; flex-direction: column; justify-content: flex-end; width: 100%; max-width: 14px; }
.seg { width: 100%; border-radius: 1px; min-height: 0; }
.s-hit { background: var(--green); }
.s-low { background: var(--amber); }
.s-empty { background: var(--red); }
.qs-blegend { display: flex; gap: 14px; color: var(--text-dim); font-size: 11px; margin-bottom: 14px; }
.qs-blegend span { display: flex; align-items: center; gap: 4px; }
.qs-blegend .seg { width: 8px; height: 8px; }
.qs-list { max-height: 260px; overflow: auto; border: 1px solid var(--border); border-radius: 8px; }
.qs-table { width: 100%; border-collapse: collapse; font-size: 12px; }
.qs-table th { position: static; padding: 7px 10px; }
.qs-table td { padding: 6px 10px; border-bottom: 1px solid var(--border); }
.qtag { font-size: 11px; border-radius: 4px; padding: 1px 7px; border: 1px solid; }
.qtag.t-low { color: var(--amber); border-color: rgba(239, 159, 39, .5); }
.qtag.t-empty { color: var(--red); border-color: rgba(226, 75, 74, .5); }
.qs-none { color: var(--text-dim); font-size: 12px; padding: 18px 0; text-align: center; }
</style>
