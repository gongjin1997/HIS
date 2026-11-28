<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Activity,
  FileCode2,
  FolderSync,
  Play,
  Plus,
  Radar,
  RefreshCw,
  ShieldCheck,
  TerminalSquare,
  Trash2,
} from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface OpsScript {
  script_id: string
  script_name: string
  interpreter: string
  content: string
  sha256: string
  ed25519_sig?: string
  description: string
  created_by: string
  updated_at: string
}

interface BasicOMTarget {
  target_id: string
  node_id: string
  hostname: string
  status: string
  exit_code: number
  output_text: string
  duration_ms: number
}

interface BasicOMJob {
  job_id: string
  job_name: string
  job_kind: string
  status: string
  total_targets: number
  succeeded_cnt: number
  failed_cnt: number
  targets?: BasicOMTarget[]
  created_by: string
  created_at: string
}

interface MonthlyStat {
  month: string
  total: number
  succeeded: number
  failed: number
}

interface NodeRow {
  node_id: string
  hostname: string
  ip_address: string
  status: string
}

interface HostGroupRow {
  group_id: string
  name: string
  node_ids: string[]
}

interface ArtifactRow {
  file_id: string
  filename: string
  verification_status: string
}

const scope = useScopeStore()
const activeTab = ref('jobs')
const loading = ref(false)

const scripts = ref<OpsScript[]>([])
const jobs = ref<BasicOMJob[]>([])
const activeJob = ref<BasicOMJob | null>(null)
const stats = ref<MonthlyStat[]>([])
const nodes = ref<NodeRow[]>([])
const hostGroups = ref<HostGroupRow[]>([])
const artifacts = ref<ArtifactRow[]>([])

// Modals
const scriptDlg = ref(false)
const scriptForm = ref({
  scriptName: '',
  interpreter: 'bash',
  description: '',
  content: '#!/usr/bin/env bash\nset -euo pipefail\nuname -a\nuptime\n',
})

const runScriptDlg = ref(false)
const runScriptForm = ref({
  jobName: '',
  scriptId: '',
  nodeIds: [] as string[],
  hostGroupId: '',
  timeoutSec: 60,
})

const transferDlg = ref(false)
const transferForm = ref({
  jobName: '',
  fileId: '',
  destRelPath: 'releases/pkg.tar.gz',
  fileMode: '0640',
  nodeIds: [] as string[],
})

const probeForm = ref({
  sourceNodeIds: [] as string[],
  targetHost: '127.0.0.1',
  targetPort: 8080,
  timeoutMs: 3000,
})

function kindLabel(k: string) {
  if (k === 'EXEC_SCRIPT') return '批量脚本'
  if (k === 'SEND_FILE') return '文件分发'
  if (k === 'TCP_PROBE') return '端口拨测'
  return k
}

function statusPill(st: string) {
  if (st === 'SUCCEEDED') return 'ks-pill-ok'
  if (st === 'FAILED') return 'ks-pill-danger'
  if (st === 'PARTIAL' || st === 'CANCELLED') return 'ks-pill-warn'
  return 'ks-pill-blue'
}

function statusText(st: string) {
  const m: Record<string, string> = {
    PENDING: '等待节点拉取',
    RUNNING: '执行中',
    SUCCEEDED: '执行成功',
    FAILED: '执行失败',
    PARTIAL: '部分成功',
    CANCELLED: '已取消',
  }
  return m[st] || st
}

function fmtTime(iso: string) {
  if (!iso) return '-'
  return new Date(iso).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const [sRes, jRes, stRes, nRes, gRes, aRes] = await Promise.all([
      api.get<{ items: OpsScript[] }>('/api/v1/foundation/scripts'),
      api.get<{ items: BasicOMJob[] }>('/api/v1/foundation/basicom/jobs?limit=30'),
      api.get<{ items: MonthlyStat[] }>('/api/v1/foundation/basicom/stats'),
      api.get<{ items: NodeRow[] }>('/api/v1/nodes?allApps=true'),
      api.get<{ items: HostGroupRow[] }>('/api/v1/exec/host-groups?allApps=true'),
      api.get<{ items: ArtifactRow[] }>('/api/v1/foundation/artifacts/detailed'),
    ])
    scripts.value = sRes.data.items || []
    jobs.value = jRes.data.items || []
    stats.value = stRes.data.items || []
    nodes.value = nRes.data.items || []
    hostGroups.value = gRes.data.items || []
    artifacts.value = (aRes.data.items || []).filter((a) => a.verification_status === 'VERIFIED')

    if (jobs.value.length > 0) {
      const target = jobs.value.find((j) => j.job_id === activeJob.value?.job_id) || jobs.value[0]
      await openJob(target.job_id)
    }
    if (!runScriptForm.value.scriptId && scripts.value.length > 0) {
      runScriptForm.value.scriptId = scripts.value[0].script_id
    }
    if (runScriptForm.value.nodeIds.length === 0 && nodes.value.length > 0) {
      const online = nodes.value.find((n) => n.status === 'ONLINE') || nodes.value[0]
      runScriptForm.value.nodeIds = [online.node_id]
      transferForm.value.nodeIds = [online.node_id]
      probeForm.value.sourceNodeIds = [online.node_id]
    }
    if (!transferForm.value.fileId && artifacts.value.length > 0) {
      transferForm.value.fileId = artifacts.value[0].file_id
    }
  } finally {
    loading.value = false
  }
}

async function openJob(jobId: string) {
  const { data } = await api.get<BasicOMJob>(`/api/v1/foundation/basicom/jobs/${jobId}`)
  activeJob.value = data
}

async function createScript() {
  try {
    await api.post('/api/v1/foundation/scripts', scriptForm.value)
    ElMessage.success('运维脚本通过静态风控校验，已签发数字签名并入库')
    scriptDlg.value = false
    scriptForm.value = { scriptName: '', interpreter: 'bash', description: '', content: '#!/usr/bin/env bash\nset -euo pipefail\nuname -a\n' }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function deleteScript(id: string) {
  try {
    await api.del(`/api/v1/foundation/scripts/${id}`)
    ElMessage.success('脚本已删除')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runScriptJob() {
  try {
    const { data } = await api.post<BasicOMJob>('/api/v1/foundation/basicom/run-script', runScriptForm.value)
    ElMessage.success('批量脚本作业已下发至边缘节点执行面')
    runScriptDlg.value = false
    activeTab.value = 'jobs'
    await load()
    await openJob(data.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runFileTransfer() {
  try {
    const { data } = await api.post<BasicOMJob>('/api/v1/foundation/basicom/send-file', transferForm.value)
    ElMessage.success('受控文件分发任务已下发')
    transferDlg.value = false
    activeTab.value = 'jobs'
    await load()
    await openJob(data.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runTCPProbe() {
  try {
    const { data } = await api.post<BasicOMJob>('/api/v1/foundation/probes/tcp', {
      sourceNodeIds: probeForm.value.sourceNodeIds,
      targets: [{ host: probeForm.value.targetHost, port: probeForm.value.targetPort }],
      timeoutMs: probeForm.value.timeoutMs,
    })
    ElMessage.success('受控 TCP 端口拨测任务已下发至节点')
    activeTab.value = 'jobs'
    await load()
    await openJob(data.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

onMounted(load)
watch(() => [scope.tenantId, scope.appId], load)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      title="基础运维作业"
      description="统一管理经过风控审查与数字签名的运维脚本库，支持向边缘节点批量执行脚本、受控目录安全文件分发与 CIDR 护栏保护下的 TCP 端口拨测。"
      :icon="TerminalSquare"
      :badge="`${scripts.length} 脚本 · ${jobs.length} 作业`"
      :tabs="[
        { key: 'jobs', label: '作业执行与输出', count: jobs.length },
        { key: 'scripts', label: '安全脚本库', count: scripts.length },
        { key: 'probe', label: 'TCP 端口拨测', count: nodes.filter((n) => n.status === 'ONLINE').length },
        { key: 'stats', label: '月度执行趋势', count: stats.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button @click="transferDlg = true"><FolderSync :size="14" /><span class="ks-gap">文件分发</span></el-button>
        <el-button v-if="activeTab === 'scripts'" type="primary" @click="scriptDlg = true"><Plus :size="14" /><span class="ks-gap">新建脚本</span></el-button>
        <el-button v-else type="primary" @click="runScriptDlg = true"><Play :size="14" /><span class="ks-gap">下发批量脚本</span></el-button>
      </template>
    </KsBanner>

    <!-- Tab 1: BasicOM Jobs & Per-Node Live Output -->
    <div v-if="activeTab === 'jobs'" class="ks-split">
      <div class="ki-card">
        <div class="ki-card__title"><span>历史作业记录</span></div>
        <div class="ks-list">
          <button
            v-for="j in jobs"
            :key="j.job_id"
            type="button"
            class="ks-list-item"
            :class="{ 'is-active': activeJob?.job_id === j.job_id }"
            @click="openJob(j.job_id)"
          >
            <div class="ks-list-item__top">
              <span class="ks-list-item__name">{{ j.job_name }}</span>
              <span class="ki-badge" :class="statusPill(j.status)">{{ statusText(j.status) }}</span>
            </div>
            <div class="ks-list-item__meta">
              <span>{{ kindLabel(j.job_kind) }} · {{ j.succeeded_cnt }}/{{ j.total_targets }} 成功</span>
              <span>{{ fmtTime(j.created_at) }}</span>
            </div>
          </button>
        </div>
      </div>

      <div v-if="activeJob" class="ks-stack">
        <div class="ki-card">
          <div class="ki-card__title">
            <div>
              <span>{{ activeJob.job_name }}</span>
              <span class="ki-badge ks-pill-blue ks-ml">{{ kindLabel(activeJob.job_kind) }}</span>
              <span class="ki-badge ks-ml" :class="statusPill(activeJob.status)">{{ statusText(activeJob.status) }}</span>
            </div>
            <el-button size="small" @click="openJob(activeJob.job_id)"><RefreshCw :size="12" /><span class="ks-gap-xs">刷新输出</span></el-button>
          </div>

          <div v-for="t in activeJob.targets || []" :key="t.target_id" class="ks-target-block">
            <div class="ks-target-head">
              <div>
                <strong class="ki-mono">{{ t.hostname || t.node_id }}</strong>
                <span class="ki-badge ks-ml" :class="statusPill(t.status)">{{ statusText(t.status) }}</span>
              </div>
              <div class="ki-muted ki-mono">退出码: {{ t.exit_code }} · 耗时: {{ t.duration_ms }} ms</div>
            </div>
            <pre class="ks-terminal ki-mono">{{ t.output_text || '等待边缘节点返回标准输出...' }}</pre>
          </div>
        </div>
      </div>
      <div v-else class="ki-card ks-empty-box">
        <p class="ki-muted">暂无运维作业记录，点击右上角「下发批量脚本」或「文件分发」即可向在线节点派发任务。</p>
      </div>
    </div>

    <!-- Tab 2: Ops Script Library -->
    <div v-else-if="activeTab === 'scripts'" class="ki-card">
      <div class="ki-card__title">
        <span><FileCode2 :size="15" class="ks-inline-icon" /> 安全签名脚本库（自动拦截高危命令）</span>
        <el-button size="small" type="primary" @click="scriptDlg = true"><Plus :size="12" /><span class="ks-gap-xs">登记新脚本</span></el-button>
      </div>
      <el-table :data="scripts" size="small" empty-text="暂无脚本">
        <el-table-column prop="script_name" label="脚本名称" min-width="170" />
        <el-table-column prop="interpreter" label="解释器" width="100">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.interpreter }}</span></template>
        </el-table-column>
        <el-table-column label="安全签名" width="130">
          <template #default="{ row }">
            <span class="ki-badge ks-pill-ok"><ShieldCheck :size="12" /><span>{{ row.ed25519_sig ? '已签名' : '已校验' }}</span></span>
          </template>
        </el-table-column>
        <el-table-column prop="description" label="用途说明" min-width="200" />
        <el-table-column label="操作" width="160">
          <template #default="{ row }">
            <div class="ki-row-actions">
              <el-button size="small" type="primary" plain @click="runScriptForm.scriptId = row.script_id; runScriptForm.jobName = `执行: ${row.script_name}`; runScriptDlg = true">
                执行
              </el-button>
              <el-button size="small" type="danger" plain @click="deleteScript(row.script_id)"><Trash2 :size="12" /></el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 3: Controlled TCP Port Probe -->
    <div v-else-if="activeTab === 'probe'" class="ki-card">
      <div class="ki-card__title">
        <span><Radar :size="15" class="ks-inline-icon" /> 节点侧受控 TCP 端口连通性拨测</span>
      </div>
      <el-form label-position="top" class="ks-probe-form">
        <el-form-item label="选择发起拨测的源主机节点" required>
          <el-select v-model="probeForm.sourceNodeIds" multiple style="width: 100%" placeholder="选择在线节点">
            <el-option v-for="n in nodes" :key="n.node_id" :label="`${n.hostname} (${n.ip_address || n.node_id}) [${n.status}]`" :value="n.node_id" />
          </el-select>
        </el-form-item>
        <div class="ks-grid-3">
          <el-form-item label="目标主机 / IP" required><el-input v-model="probeForm.targetHost" placeholder="127.0.0.1" /></el-form-item>
          <el-form-item label="目标端口" required><el-input-number v-model="probeForm.targetPort" :min="1" :max="65535" style="width: 100%" /></el-form-item>
          <el-form-item label="超时时间 (ms)"><el-input-number v-model="probeForm.timeoutMs" :min="200" :max="15000" style="width: 100%" /></el-form-item>
        </div>
        <el-button type="primary" @click="runTCPProbe"><Radar :size="14" /><span class="ks-gap">下发端口拨测任务</span></el-button>
      </el-form>
    </div>

    <!-- Tab 4: 12-Month Stats -->
    <div v-else class="ki-card">
      <div class="ki-card__title">
        <span><Activity :size="15" class="ks-inline-icon" /> 近 12 个月运维作业执行统计</span>
      </div>
      <el-table :data="stats" size="small">
        <el-table-column prop="month" label="统计月份" width="140"><template #default="{ row }"><span class="ki-mono">{{ row.month }}</span></template></el-table-column>
        <el-table-column prop="total" label="作业总数" width="120"><template #default="{ row }"><span class="ki-num">{{ row.total }}</span></template></el-table-column>
        <el-table-column prop="succeeded" label="成功数" width="120"><template #default="{ row }"><span class="ki-badge ks-pill-ok">{{ row.succeeded }}</span></template></el-table-column>
        <el-table-column prop="failed" label="失败 / 部分失败" width="140"><template #default="{ row }"><span class="ki-badge" :class="row.failed > 0 ? 'ks-pill-danger' : 'ks-pill-neutral'">{{ row.failed }}</span></template></el-table-column>
      </el-table>
    </div>

    <!-- Create Ops Script Modal -->
    <el-dialog v-model="scriptDlg" title="登记运维脚本（内置高危命令静态风控）" width="580px">
      <el-form label-position="top">
        <div class="ks-grid-2">
          <el-form-item label="脚本名称" required><el-input v-model="scriptForm.scriptName" placeholder="例如: 磁盘与负载健康巡检" /></el-form-item>
          <el-form-item label="解释器" required>
            <el-select v-model="scriptForm.interpreter" style="width: 100%">
              <el-option label="bash" value="bash" />
              <el-option label="sh" value="sh" />
              <el-option label="python3" value="python3" />
            </el-select>
          </el-form-item>
        </div>
        <el-form-item label="用途说明"><el-input v-model="scriptForm.description" /></el-form-item>
        <el-form-item label="脚本正文" required>
          <el-input v-model="scriptForm.content" type="textarea" :rows="8" class="ki-mono" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="scriptDlg = false">取消</el-button>
        <el-button type="primary" @click="createScript">风控校验并签名入库</el-button>
      </template>
    </el-dialog>

    <!-- Run Script Modal -->
    <el-dialog v-model="runScriptDlg" title="向节点批量下发脚本作业" width="520px">
      <el-form label-position="top">
        <el-form-item label="作业名称"><el-input v-model="runScriptForm.jobName" placeholder="例如: 生产节点健康巡检" /></el-form-item>
        <el-form-item label="选择已签名脚本" required>
          <el-select v-model="runScriptForm.scriptId" style="width: 100%">
            <el-option v-for="s in scripts" :key="s.script_id" :label="`${s.script_name} (${s.interpreter})`" :value="s.script_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="目标主机节点">
          <el-select v-model="runScriptForm.nodeIds" multiple style="width: 100%" placeholder="直接勾选主机节点">
            <el-option v-for="n in nodes" :key="n.node_id" :label="`${n.hostname} [${n.status}]`" :value="n.node_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="或按主机组选择">
          <el-select v-model="runScriptForm.hostGroupId" clearable style="width: 100%" placeholder="可选：按主机组批量匹配">
            <el-option v-for="g in hostGroups" :key="g.group_id" :label="`${g.name} (${g.node_ids?.length || 0} 台)`" :value="g.group_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="执行超时（秒）"><el-input-number v-model="runScriptForm.timeoutSec" :min="5" :max="1800" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="runScriptDlg = false">取消</el-button>
        <el-button type="primary" @click="runScriptJob">确认下发</el-button>
      </template>
    </el-dialog>

    <!-- File Transfer Modal -->
    <el-dialog v-model="transferDlg" title="安全文件分发（受控相对目录与哈希校验）" width="520px">
      <el-form label-position="top">
        <el-form-item label="分发任务名"><el-input v-model="transferForm.jobName" placeholder="例如: 分发配置包至应用节点" /></el-form-item>
        <el-form-item label="选择已验签制品文件" required>
          <el-select v-model="transferForm.fileId" style="width: 100%">
            <el-option v-for="a in artifacts" :key="a.file_id" :label="a.filename" :value="a.file_id" />
          </el-select>
        </el-form-item>
        <div class="ks-grid-2">
          <el-form-item label="沙箱内相对目标路径" required><el-input v-model="transferForm.destRelPath" placeholder="releases/app.tar.gz" /></el-form-item>
          <el-form-item label="文件权限位"><el-input v-model="transferForm.fileMode" placeholder="0640" /></el-form-item>
        </div>
        <el-form-item label="目标主机节点" required>
          <el-select v-model="transferForm.nodeIds" multiple style="width: 100%">
            <el-option v-for="n in nodes" :key="n.node_id" :label="`${n.hostname} [${n.status}]`" :value="n.node_id" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="transferDlg = false">取消</el-button>
        <el-button type="primary" @click="runFileTransfer">开始分发</el-button>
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

.ks-ml {
  margin-left: 8px;
}

.ks-inline-icon {
  vertical-align: -2px;
  margin-right: 6px;
}

.ks-split {
  display: grid;
  grid-template-columns: 300px minmax(0, 1fr);
  gap: var(--ki-space-4);
  align-items: start;
}

@media (max-width: 1024px) {
  .ks-split {
    grid-template-columns: 1fr;
  }
}

.ks-stack {
  display: flex;
  flex-direction: column;
  gap: var(--ki-space-4);
  min-width: 0;
}

.ks-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ks-list-item {
  padding: 12px;
  border-radius: var(--ki-radius-md);
  border: 1px solid var(--ki-border-subtle);
  background-color: var(--ki-bg-subtle);
  text-align: left;
  cursor: pointer;
}

.ks-list-item.is-active {
  border-color: var(--ki-brand);
  background-color: var(--ki-sider-active-bg);
}

.ks-list-item__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.ks-list-item__name {
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
  font-size: var(--ki-fs-sm);
}

.ks-list-item__meta {
  display: flex;
  justify-content: space-between;
  margin-top: 6px;
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-muted);
}

.ks-target-block {
  margin-top: var(--ki-space-3);
  border: 1px solid var(--ki-border-subtle);
  border-radius: var(--ki-radius-md);
  overflow: hidden;
}

.ks-target-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 14px;
  background-color: var(--ki-bg-subtle);
  border-bottom: 1px solid var(--ki-border-subtle);
  font-size: var(--ki-fs-xs);
}

.ks-terminal {
  margin: 0;
  padding: 12px 14px;
  background-color: var(--ki-bg-terminal);
  color: var(--ki-term-fg);
  font-size: 12px;
  line-height: 1.5;
  max-height: 220px;
  overflow-y: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.ks-empty-box {
  padding: 36px;
  text-align: center;
}

.ks-probe-form {
  max-width: 680px;
}

.ks-grid-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.ks-grid-3 {
  display: grid;
  grid-template-columns: 1.5fr 1fr 1fr;
  gap: 12px;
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

.ks-pill-neutral {
  background-color: var(--ki-status-neutral-subtle);
  border: 1px solid var(--ki-status-neutral-border);
  color: var(--ki-status-neutral-text);
}
</style>
