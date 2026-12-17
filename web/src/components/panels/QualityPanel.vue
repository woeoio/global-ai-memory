<template>
  <div class="panel quality">
    <div class="panel-scroll">
      <div class="p-intro">
        <h3>检索质量诊断 <span>RETRIEVAL QUALITY</span></h3>
        <p>基于真实查询日志统计词法命中率。空结果率 + 低分率持续 &gt;15% 且抽查确认漏召回时，即达到引入向量检索（v2）的量化标准。</p>
      </div>

      <div v-if="loading" class="loading">正在加载查询日志…</div>
      <template v-else-if="qs">
        <div class="qs-grid">
          <div class="qs-item"><b>{{ qs.total }}</b><span>总查询</span></div>
          <div class="qs-item hit"><b>{{ pct(qs.hit_rate) }}<i>%</i></b><span>命中 {{ qs.hits }}</span></div>
          <div class="qs-item low"><b>{{ pct(qs.low_rate) }}<i>%</i></b><span>低分 {{ qs.low }}</span></div>
          <div class="qs-item empty"><b>{{ pct(qs.empty_rate) }}<i>%</i></b><span>空结果 {{ qs.empty }}</span></div>
        </div>

        <div class="p-block">
          <div class="block-title">{{ qs.days?.length || 0 }} 天趋势 <small>命中 / 低分 / 空结果</small></div>
          <div class="qs-bars" v-if="qs.days?.length">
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
        </div>

        <div class="p-block">
          <div class="block-title">低分 / 空结果查询清单 <small>Top {{ qs.low_queries?.length || 0 }}</small></div>
          <div class="qs-list" v-if="qs.low_queries?.length">
            <table class="dt">
              <thead><tr><th>时间</th><th>查询词</th><th>结果</th><th>词法分</th></tr></thead>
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
        </div>
        <p class="foot-note">仅统计带检索词的查询（浏览模式不计入）· 数据来源 data/query_log.jsonl</p>
      </template>

      <div v-else class="loading err">加载失败：{{ error }}</div>
    </div>
    <div class="panel-foot">
      <span class="dim">决策依据 · 积累 2~4 周数据后评估 v2 向量检索</span>
      <button class="pbtn" @click="load">刷新</button>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { getQueryStats } from '../../api'

const qs = ref(null)
const loading = ref(true)
const error = ref('')

const maxDayTotal = computed(() => {
  if (!qs.value?.days?.length) return 1
  return Math.max(1, ...qs.value.days.map(d => d.total))
})
const pct = v => Math.round((v || 0) * 100)
function segH(d, key) {
  if (!d[key]) return '0px'
  return Math.max(2, Math.round((d[key] / maxDayTotal.value) * 46)) + 'px'
}
function fmtTime(iso) {
  const d = new Date(iso)
  const p = n => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
async function load() {
  loading.value = true
  error.value = ''
  try { qs.value = await getQueryStats() }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}
onMounted(load)
</script>

<style scoped>
.panel { display: flex; flex-direction: column; height: 100%; }
.panel-scroll { flex: 1; overflow-y: auto; padding: 22px 24px; }
.p-intro h3 { font-size: 16px; color: #eaf6ff; letter-spacing: .05em; margin-bottom: 8px; }
.p-intro h3 span { font-size: 10px; letter-spacing: .14em; color: #5f82a4; font-weight: 400; margin-left: 8px; }
.p-intro p { font-size: 12px; line-height: 1.7; color: #8aa9c6; }
.loading { padding: 40px 0; text-align: center; color: #6d8bab; font-size: 13px; }
.loading.err { color: #ff8a90; }
.qs-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin: 20px 0; }
.qs-item { border: 1px solid rgba(90, 170, 235, .2); border-radius: 9px; padding: 12px 14px; display: flex; flex-direction: column; gap: 4px; background: rgba(16, 34, 58, .35); }
.qs-item b { font-size: 24px; font-weight: 600; color: #dcefff; font-variant-numeric: tabular-nums; }
.qs-item span { color: #7597b6; font-size: 11px; }
.qs-item b i { font-style: normal; font-size: 13px; }
.qs-item.hit b { color: #4dffa8; } .qs-item.low b { color: #ffd36e; } .qs-item.empty b { color: #ff8a90; }
.p-block { margin-bottom: 22px; }
.block-title { font-size: 12px; color: #b8d4ee; letter-spacing: .05em; margin-bottom: 12px; padding-bottom: 8px; border-bottom: 1px solid rgba(90, 170, 235, .14); }
.block-title small { float: right; color: #5f82a4; font-size: 10px; }
.qs-bars { display: flex; align-items: flex-end; gap: 2px; height: 52px; }
.qs-day { flex: 1; display: flex; justify-content: center; }
.qs-col { display: flex; flex-direction: column; justify-content: flex-end; width: 100%; max-width: 14px; }
.seg { width: 100%; border-radius: 1px; min-height: 0; }
.s-hit { background: #4dffa8; } .s-low { background: #ffd36e; } .s-empty { background: #ff8a90; }
.qs-blegend { display: flex; gap: 16px; color: #7597b6; font-size: 11px; margin-top: 10px; }
.qs-blegend span { display: flex; align-items: center; gap: 5px; }
.qs-blegend .seg { width: 8px; height: 8px; }
.qs-list { max-height: 280px; overflow-y: auto; border: 1px solid rgba(90, 170, 235, .16); border-radius: 8px; }
.dt { width: 100%; border-collapse: collapse; font-size: 12px; }
.dt th { position: sticky; top: 0; background: rgba(12, 28, 50, .95); color: #7597b6; font-weight: 500; text-align: left; padding: 8px 11px; border-bottom: 1px solid rgba(90, 170, 235, .18); }
.dt td { padding: 7px 11px; border-bottom: 1px solid rgba(90, 170, 235, .09); color: #cfe0f2; word-break: break-all; }
.dim { color: #6d8bab !important; }
.qtag { font-size: 11px; border-radius: 4px; padding: 1px 7px; border: 1px solid; }
.qtag.t-low { color: #ffd36e; border-color: rgba(255, 211, 110, .45); }
.qtag.t-empty { color: #ff8a90; border-color: rgba(255, 138, 144, .45); }
.qs-none { color: #6d8bab; font-size: 12px; padding: 24px 0; text-align: center; }
.foot-note { font-size: 10.5px; color: #587797; margin-top: 8px; }
.panel-foot { flex-shrink: 0; display: flex; align-items: center; gap: 12px; padding: 13px 24px; border-top: 1px solid rgba(90, 170, 235, .16); }
.panel-foot .dim { font-size: 10.5px; color: #587797; flex: 1; }
.pbtn { cursor: pointer; font-family: inherit; font-size: 12px; padding: 6px 16px; color: #bfe8ff; background: rgba(30, 80, 125, .4); border: 1px solid rgba(90, 190, 255, .4); border-radius: 6px; }
.pbtn:hover { background: rgba(40, 110, 170, .55); }
</style>
