<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Activity, ArrowLeftRight, CheckCircle2, Network, Play, Plus, RefreshCw, ShieldAlert } from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface RouterRow {
  router_id: string
  name: string
  listen_host: string
  rate_limit_qps: number
  burst: number
}

interface RouteRow {
  route_id: string
  router_id: string
  route_key: string
  name: string
  path_prefix: string
  upstream_url: string
  is_default: boolean
  timeout_ms: number
}

interface BreakerRow {
  key: string
  state: string
  consecutive_failures: number
}

interface CallLogRow {
  log_id: string
  route_key: string
  method: string
  request_path: string
  upstream_code: number
  outcome: string
  latency_ms: number
  error_message?: string
  occurred_at: string
}

interface TelemetrySummary {
  history_count: number
  history_success_count: number
  today_count: number
  today_success_count: number
  rate_limited_count: number
  circuit_open_count: number
  p50_latency_ms: number
  p95_latency_ms: number
  seven_day_series: Array<{ key: string; total: number; succeeded: number; failed: number; rate_limited: number; avg_latency_ms: number }>
  twelve_month_series: Array<{ key: string; total: number; succeeded: number; failed: number; rate_limited: number; avg_latency_ms: number }>
}

const scope = useScopeStore()
const activeTab = ref('routes')
const loading = ref(false)
const routeVersion = ref(1)
const routers = ref<RouterRow[]>([])
const routes = ref<RouteRow[]>([])
const breakers = ref<BreakerRow[]>([])
const callLogs = ref<CallLogRow[]>([])
const summary = ref<TelemetrySummary | null>(null)

const routeDlg = ref(false)
const routeForm = ref({ routerId: 'rtr-edge-main', name: '', pathPrefix: '/api/', upstreamUrl: 'http://10.20.1.15:8080', isDefault: false })

// Sandbox Debugger
const sandboxForm = ref({ routeId: '', method: 'GET', path: '/healthy', body: '' })
const sandboxBusy = ref(false)
const sandboxResp = ref<{ statusCode?: number; latencyMs?: number; body?: string; error?: string } | null>(null)

function fmtTime(iso: string) {
  if (!iso) return '-'
  return new Date(iso).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const [rtrs, rts, logs, sum] = await Promise.all([
      api.get<{ items: RouterRow[]; routeVersion: number }>('/api/v1/gateway/routers'),
      api.get<{ items: RouteRow[]; routeVersion: number; breakers?: BreakerRow[] }>('/api/v1/gateway/routes'),
      api.get<{ items: CallLogRow[] }>('/api/v1/gateway/telemetry/logs?limit=50'),
      api.get<TelemetrySummary>('/api/v1/gateway/telemetry/summary'),
    ])
    routers.value = rtrs.data.items || []
    routes.value = rts.data.items || []
    routeVersion.value = rts.data.routeVersion || 1
    breakers.value = rts.data.breakers || []
    callLogs.value = logs.data.items || []
    summary.value = sum.data
    if (routers.value.length > 0 && !routeForm.value.routerId) {
      routeForm.value.routerId = routers.value[0].router_id
    }
    if (routes.value.length > 0 && !sandboxForm.value.routeId) {
      sandboxForm.value.routeId = routes.value[0].route_id
    }
  } finally {
    loading.value = false
  }
}

async function createRoute() {
  try {
    await api.post('/api/v1/gateway/routes', routeForm.value)
    ElMessage.success('路由规则已添加并热更新生效')
    routeDlg.value = false
    routeForm.value = { routerId: routers.value[0]?.router_id || '', name: '', pathPrefix: '/api/', upstreamUrl: 'http://10.20.1.15:8080', isDefault: false }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function setDefault(routeId: string) {
  try {
    await api.post(`/api/v1/gateway/routes/${routeId}/set-default`)
    ElMessage.success('默认路由已平滑切换')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runSandboxTest() {
  if (!sandboxForm.value.routeId) return
  sandboxBusy.value = true
  sandboxResp.value = null
  try {
    const { data } = await api.post<{ statusCode: number; latencyMs: number; body: string }>('/api/v1/gateway/sandbox/test', {
      routeId: sandboxForm.value.routeId,
      method: sandboxForm.value.method,
      path: sandboxForm.value.path,
      body: sandboxForm.value.body,
    })
    sandboxResp.value = data
    await load()
  } catch (e) {
    sandboxResp.value = { error: e instanceof ApiError ? e.message : String(e) }
  } finally {
    sandboxBusy.value = false
  }
}

onMounted(load)
watch(() => [scope.tenantId, scope.appId], load)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      title="API 网关与流量监控"
      description="管理动态反向代理路由规则、GCRA 精准限流与三态熔断保护，支持在线沙箱调试与 7 日 / 12 月多维调用延迟统计。"
      :icon="Network"
      :badge="`路由快照 v${routeVersion}`"
      :tabs="[
        { key: 'routes', label: '流量路由与熔断', count: routes.length },
        { key: 'sandbox', label: '在线沙箱调试', count: routes.length },
        { key: 'telemetry', label: '调用日志与趋势', count: callLogs.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button type="primary" @click="routeDlg = true"><Plus :size="14" /><span class="ks-gap">新建路由</span></el-button>
      </template>
    </KsBanner>

    <!-- Summary KPI Row -->
    <div class="ks-kpi-row">
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">网关实例</div>
        <div class="ks-mini-kpi__val ki-num">{{ routers.length }}</div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">累计代理调用</div>
        <div class="ks-mini-kpi__val ki-num">{{ summary?.history_count ?? 0 }}</div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">成功率</div>
        <div class="ks-mini-kpi__val ki-num">
          {{ summary && summary.history_count > 0 ? ((summary.history_success_count / summary.history_count) * 100).toFixed(1) : '100.0' }}%
        </div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">P50 / P95 延迟</div>
        <div class="ks-mini-kpi__val ki-num">{{ summary?.p50_latency_ms ?? 0 }} / {{ summary?.p95_latency_ms ?? 0 }} ms</div>
      </div>
    </div>

    <!-- Tab 1: Routes & Circuit Breakers -->
    <div v-if="activeTab === 'routes'" class="ks-stack">
      <div class="ki-card">
        <div class="ki-card__title"><span>动态反向代理路由表（代理入口：/proxy/&lt;routeKey&gt;/*）</span></div>
        <el-table :data="routes" size="small">
          <el-table-column prop="name" label="路由名称" min-width="150" />
          <el-table-column prop="route_key" label="代理路由键" width="140">
            <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.route_key || row.route_id }}</span></template>
          </el-table-column>
          <el-table-column prop="path_prefix" label="匹配路径" width="140">
            <template #default="{ row }"><span class="ki-mono">{{ row.path_prefix }}</span></template>
          </el-table-column>
          <el-table-column prop="upstream_url" label="目标上游地址" min-width="210">
            <template #default="{ row }"><span class="ki-mono">{{ row.upstream_url }}</span></template>
          </el-table-column>
          <el-table-column label="路由属性" width="120">
            <template #default="{ row }">
              <span v-if="row.is_default" class="ki-badge ks-pill-ok"><CheckCircle2 :size="12" /><span>默认路由</span></span>
              <span v-else class="ki-muted">常规规则</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="130">
            <template #default="{ row }">
              <el-button size="small" :disabled="row.is_default" @click="setDefault(row.route_id)">
                <ArrowLeftRight :size="12" /><span class="ks-gap-xs">设为默认</span>
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div v-if="breakers.length > 0" class="ki-card">
        <div class="ki-card__title"><span><ShieldAlert :size="15" class="ks-inline-icon" /> 三态熔断器实时状态</span></div>
        <el-table :data="breakers" size="small">
          <el-table-column prop="key" label="网关 / 路由标识" min-width="200"><template #default="{ row }"><span class="ki-mono">{{ row.key }}</span></template></el-table-column>
          <el-table-column label="当前状态" width="140">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.state === 'CLOSED' ? 'ks-pill-ok' : row.state === 'OPEN' ? 'ks-pill-danger' : 'ks-pill-warn'">{{ row.state }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="consecutive_failures" label="连续失败次数" width="130" />
        </el-table>
      </div>
    </div>

    <!-- Tab 2: Online API Sandbox -->
    <div v-else-if="activeTab === 'sandbox'" class="ki-card">
      <div class="ki-card__title"><span>在线 API 沙箱调试（内置 SSRF 防护与自动记录调用日志）</span></div>
      <el-form label-position="top" class="ks-sandbox-form">
        <div class="ks-grid-3">
          <el-form-item label="选择已注册目标路由" required>
            <el-select v-model="sandboxForm.routeId" style="width: 100%">
              <el-option v-for="r in routes" :key="r.route_id" :label="`${r.name} (${r.upstream_url})`" :value="r.route_id" />
            </el-select>
          </el-form-item>
          <el-form-item label="HTTP 方法">
            <el-select v-model="sandboxForm.method" style="width: 100%">
              <el-option v-for="m in ['GET', 'POST', 'PUT', 'DELETE']" :key="m" :label="m" :value="m" />
            </el-select>
          </el-form-item>
          <el-form-item label="子路径">
            <el-input v-model="sandboxForm.path" placeholder="/healthy" />
          </el-form-item>
        </div>
        <el-form-item v-if="sandboxForm.method !== 'GET'" label="请求体 (JSON)">
          <el-input v-model="sandboxForm.body" type="textarea" :rows="4" class="ki-mono" />
        </el-form-item>
        <el-button type="primary" :loading="sandboxBusy" @click="runSandboxTest">
          <Play :size="14" /><span class="ks-gap">发送沙箱测试请求</span>
        </el-button>
      </el-form>

      <div v-if="sandboxResp" class="ks-sandbox-out">
        <div class="ks-sandbox-out__head">
          <span v-if="sandboxResp.error" class="ki-badge ks-pill-danger">请求拦截 / 异常</span>
          <span v-else class="ki-badge ks-pill-ok ki-mono">HTTP {{ sandboxResp.statusCode }} · {{ sandboxResp.latencyMs }} ms</span>
        </div>
        <pre class="ks-terminal ki-mono">{{ sandboxResp.error || sandboxResp.body || '(空响应体)' }}</pre>
      </div>
    </div>

    <!-- Tab 3: Telemetry Logs & 7D Trend -->
    <div v-else class="ks-stack">
      <div class="ki-card">
        <div class="ki-card__title"><span><Activity :size="15" class="ks-inline-icon" /> 近 7 日网关调用趋势</span></div>
        <el-table :data="summary?.seven_day_series || []" size="small">
          <el-table-column prop="key" label="日期" width="140"><template #default="{ row }"><span class="ki-mono">{{ row.key }}</span></template></el-table-column>
          <el-table-column prop="total" label="请求总数" width="120"><template #default="{ row }"><span class="ki-num">{{ row.total }}</span></template></el-table-column>
          <el-table-column prop="failed" label="异常 / 限流 / 熔断" width="150"><template #default="{ row }"><span class="ki-num">{{ row.failed }}</span></template></el-table-column>
          <el-table-column label="平均响应延迟" width="140"><template #default="{ row }"><span class="ki-mono">{{ (row.avg_latency_ms || 0).toFixed(1) }} ms</span></template></el-table-column>
        </el-table>
      </div>

      <div class="ki-card">
        <div class="ki-card__title"><span>实时网关调用明细日志</span></div>
        <el-table :data="callLogs" size="small" empty-text="暂无代理调用日志，可在「在线沙箱调试」发送测试请求">
          <el-table-column prop="route_key" label="路由键" width="130"><template #default="{ row }"><span class="ki-mono">{{ row.route_key }}</span></template></el-table-column>
          <el-table-column label="请求" min-width="180">
            <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono ks-mr">{{ row.method }}</span><span class="ki-mono">{{ row.request_path || '/' }}</span></template>
          </el-table-column>
          <el-table-column label="结果" width="140">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.outcome === 'OK' ? 'ks-pill-ok' : 'ks-pill-danger'">{{ row.outcome }} ({{ row.upstream_code }})</span>
            </template>
          </el-table-column>
          <el-table-column label="耗时" width="90"><template #default="{ row }"><span class="ki-mono">{{ row.latency_ms }} ms</span></template></el-table-column>
          <el-table-column label="时间" width="155"><template #default="{ row }"><span class="ki-muted">{{ fmtTime(row.occurred_at) }}</span></template></el-table-column>
        </el-table>
      </div>
    </div>

    <el-dialog v-model="routeDlg" title="新建流量路由规则" width="480px">
      <el-form label-position="top">
        <el-form-item label="所属网关实例" required>
          <el-select v-model="routeForm.routerId" style="width: 100%">
            <el-option v-for="rt in routers" :key="rt.router_id" :label="`${rt.name} (${rt.listen_host})`" :value="rt.router_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="路由名称" required><el-input v-model="routeForm.name" placeholder="例如: 检验科 LIS 服务" /></el-form-item>
        <el-form-item label="路径前缀" required><el-input v-model="routeForm.pathPrefix" placeholder="/api/lis" /></el-form-item>
        <el-form-item label="目标上游地址" required><el-input v-model="routeForm.upstreamUrl" placeholder="http://10.20.1.25:8083" /></el-form-item>
        <el-form-item label="设为默认路由">
          <el-switch v-model="routeForm.isDefault" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="routeDlg = false">取消</el-button>
        <el-button type="primary" @click="createRoute">确认添加</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.ks-gap {
  margin-left: 6px;
}

.ks-gap-xs {
  margin-left: 4px;
}

.ks-mr {
  margin-right: 6px;
}

.ks-inline-icon {
  vertical-align: -2px;
  margin-right: 6px;
}

.ks-kpi-row {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--ki-space-3);
  margin-bottom: var(--ki-space-4);
}

@media (max-width: 900px) {
  .ks-kpi-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ks-mini-kpi {
  padding: 14px 18px;
}

.ks-mini-kpi__label {
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-muted);
}

.ks-mini-kpi__val {
  margin-top: 4px;
  font-size: 22px;
  font-weight: var(--ki-fw-bold);
  color: var(--ki-text-primary);
}

.ks-stack {
  display: flex;
  flex-direction: column;
  gap: var(--ki-space-4);
}

.ks-sandbox-form {
  max-width: 820px;
}

.ks-grid-3 {
  display: grid;
  grid-template-columns: 2fr 1fr 1.5fr;
  gap: 12px;
}

.ks-sandbox-out {
  margin-top: var(--ki-space-4);
  border: 1px solid var(--ki-border-subtle);
  border-radius: var(--ki-radius-md);
  overflow: hidden;
}

.ks-sandbox-out__head {
  padding: 10px 14px;
  background-color: var(--ki-bg-subtle);
  border-bottom: 1px solid var(--ki-border-subtle);
}

.ks-terminal {
  margin: 0;
  padding: 14px;
  background-color: var(--ki-bg-terminal);
  color: var(--ki-term-fg);
  font-size: 12px;
  max-height: 260px;
  overflow-y: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.ks-pill-ok {
  background-color: var(--ki-status-ok-subtle);
  border: 1px solid var(--ki-status-ok-border);
  color: var(--ki-status-ok-text);
}

.ks-pill-blue {
  background-color: var(--ki-status-running-subtle);
  border: 1px solid var(--ki-status-running-border);
  color: var(--ki-status-running-text);
}

.ks-pill-warn {
  background-color: var(--ki-status-warn-subtle);
  border: 1px solid var(--ki-status-warn-border);
  color: var(--ki-status-warn-text);
}

.ks-pill-danger {
  background-color: var(--ki-status-danger-subtle);
  border: 1px solid var(--ki-status-danger-border);
  color: var(--ki-status-danger-text);
}
</style>
