<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Copy, KeyRound, Plus, Radio, RefreshCw, RotateCw, Server, ShieldAlert, Trash2 } from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface HostMetrics {
  os_info?: string
  kernel_version?: string
  cpu_cores?: number
  memory_total_mb?: number
  memory_used_mb?: number
  disk_total_gb?: number
  disk_used_gb?: number
  load1?: number
  uptime_sec?: number
}

interface NodeItem {
  node_id: string
  hostname: string
  ip_address: string
  os_arch: string
  agent_version: string
  status: string
  zone?: string
  relay_id?: string
  labels?: Record<string, string>
  metrics?: HostMetrics
  cred_version: number
  last_seen_at: string
  enrolled_at: string
}

interface RelayItem {
  relay_id: string
  relay_name: string
  zone: string
  endpoint_url: string
  status: string
  cas_hits: number
  relay_version: string
  last_seen_at: string
}

interface HostGroupItem {
  group_id: string
  name: string
  description: string
  node_ids: string[]
}

interface ExecTaskItem {
  exec_task_id: string
  node_id: string
  caller_domain: string
  task_kind: string
  status: string
  exit_code: number
  duration_ms: number
  created_at: string
}

const scope = useScopeStore()
const activeTab = ref('nodes')
const nodes = ref<NodeItem[]>([])
const relays = ref<RelayItem[]>([])
const hostGroups = ref<HostGroupItem[]>([])
const execTasks = ref<ExecTaskItem[]>([])
const loading = ref(false)
const statusFilter = ref<'ALL' | 'ONLINE' | 'DEGRADED' | 'OFFLINE'>('ALL')
const keyword = ref('')

// Enroll wizard modal
const enrollModal = ref(false)
const enrollZone = ref('dc-a')
const enrollTTL = ref(15)
const issuedToken = ref('')
const issuing = ref(false)

// Host group modal
const groupDlg = ref(false)
const groupForm = ref({ name: '', description: '', nodeIds: [] as string[] })

// Detail drawer
const detailNode = ref<NodeItem | null>(null)
const drawerOpen = ref(false)
const rotatedCred = ref<{ nodeId: string; hostname: string; cred: string } | null>(null)

const counts = computed(() => {
  const all = nodes.value.length
  const online = nodes.value.filter((n) => n.status === 'ONLINE').length
  const degraded = nodes.value.filter((n) => n.status === 'DEGRADED' || n.status === 'ISOLATED').length
  const offline = nodes.value.filter((n) => n.status === 'OFFLINE' || n.status === 'REVOKED').length
  return { all, online, degraded, offline }
})

const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return nodes.value.filter((n) => {
    if (statusFilter.value === 'ONLINE' && n.status !== 'ONLINE') return false
    if (statusFilter.value === 'DEGRADED' && n.status !== 'DEGRADED' && n.status !== 'ISOLATED') return false
    if (statusFilter.value === 'OFFLINE' && n.status !== 'OFFLINE' && n.status !== 'REVOKED') return false
    if (!q) return true
    return n.hostname.toLowerCase().includes(q) || n.ip_address.toLowerCase().includes(q) || n.node_id.toLowerCase().includes(q)
  })
})

const enrollCommand = computed(() => {
  const origin = window.location.origin
  return `./bin/liveops-node --server ${origin} --enroll-token ${issuedToken.value}`
})

function statusMeta(st: string) {
  switch (st) {
    case 'ONLINE':
    case 'SUCCEEDED':
      return { label: st === 'ONLINE' ? '运行中' : '已完成', cls: 'ks-pill-ok' }
    case 'DEGRADED':
    case 'ISOLATED':
    case 'RUNNING':
      return { label: st === 'ISOLATED' ? '已隔离' : st === 'RUNNING' ? '执行中' : '心跳降级', cls: 'ks-pill-warn' }
    case 'REVOKED':
    case 'FAILED':
      return { label: st === 'REVOKED' ? '已吊销' : '失败', cls: 'ks-pill-danger' }
    case 'PENDING':
      return { label: '待拉取', cls: 'ks-pill-blue' }
    default:
      return { label: '已离线', cls: 'ks-pill-danger' }
  }
}

function fmtRelative(iso: string) {
  if (!iso) return '-'
  const sec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (sec < 30) return '刚刚'
  if (sec < 60) return `${sec} 秒前`
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`
  return new Date(iso).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const [nRes, rRes, gRes, tRes] = await Promise.all([
      api.get<{ items: NodeItem[] }>('/api/v1/nodes?allApps=true'),
      api.get<{ items: RelayItem[] }>('/api/v1/exec/relays?allApps=true'),
      api.get<{ items: HostGroupItem[] }>('/api/v1/exec/host-groups?allApps=true'),
      api.get<{ items: ExecTaskItem[] }>('/api/v1/exec/tasks?allApps=true'),
    ])
    nodes.value = nRes.data.items || []
    relays.value = rRes.data.items || []
    hostGroups.value = gRes.data.items || []
    execTasks.value = tRes.data.items || []
    if (detailNode.value) {
      const updated = nodes.value.find((n) => n.node_id === detailNode.value?.node_id)
      if (updated) detailNode.value = updated
    }
  } finally {
    loading.value = false
  }
}

function openEnrollModal() {
  issuedToken.value = ''
  enrollModal.value = true
}

async function generateToken() {
  issuing.value = true
  try {
    const { data } = await api.post<{ token: string }>('/api/v1/nodes/enroll-tokens', {
      ttlMinutes: enrollTTL.value,
      labels: { zone: enrollZone.value },
    })
    issuedToken.value = data.token
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  } finally {
    issuing.value = false
  }
}

async function copyText(text: string, msg = '已复制到剪贴板') {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(msg)
  } catch {
    ElMessage.info('请手动选中并复制')
  }
}

function openDetail(node: NodeItem) {
  detailNode.value = node
  drawerOpen.value = true
}

async function rotateCred(node: NodeItem) {
  try {
    const { data } = await api.post<{ newCredential: string }>(`/api/v1/nodes/${node.node_id}/rotate-credential`)
    rotatedCred.value = { nodeId: node.node_id, hostname: node.hostname, cred: data.newCredential }
    ElMessage.success(`节点 ${node.hostname} 安全凭据已轮换`)
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function setAction(node: NodeItem, act: 'isolate' | 'unisolate' | 'revoke') {
  if (act === 'revoke') {
    try {
      await ElMessageBox.confirm(`吊销后节点「${node.hostname}」将立即断开控制面通信且无法恢复，确认继续？`, '吊销节点确认', {
        type: 'warning',
      })
    } catch {
      return
    }
  }
  try {
    await api.post(`/api/v1/nodes/${node.node_id}/${act}`)
    ElMessage.success('节点状态已更新')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function createHostGroup() {
  try {
    await api.post('/api/v1/exec/host-groups', groupForm.value)
    ElMessage.success('主机组已创建')
    groupDlg.value = false
    groupForm.value = { name: '', description: '', nodeIds: [] }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function deleteHostGroup(id: string) {
  try {
    await api.del(`/api/v1/exec/host-groups/${id}`)
    ElMessage.success('主机组已删除')
    await load()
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
      title="节点与零信任执行面"
      description="统一纳管数据中心与跨隔离区主机节点，支持一次性令牌安全接入、实时资源指标采集、多区中转节点（Relay）、主机分组与执行面任务追踪。"
      :icon="Server"
      :badge="`${counts.online}/${counts.all} 在线`"
      :tabs="[
        { key: 'nodes', label: '主机节点池', count: nodes.length },
        { key: 'relays', label: '区域中转节点 (Relay)', count: relays.length },
        { key: 'groups', label: '主机组管理', count: hostGroups.length },
        { key: 'tasks', label: '执行面任务记录', count: execTasks.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button v-if="activeTab === 'groups'" type="primary" @click="groupDlg = true"><Plus :size="14" /><span class="ks-gap">新建主机组</span></el-button>
        <el-button v-else type="primary" @click="openEnrollModal"><Plus :size="14" /><span class="ks-gap">接入新节点</span></el-button>
      </template>
    </KsBanner>

    <!-- Tab 1: Nodes Fleet -->
    <template v-if="activeTab === 'nodes'">
      <div class="ki-chips">
        <div class="ki-chip" :class="{ 'ki-chip--active': statusFilter === 'ALL' }" @click="statusFilter = 'ALL'">
          <div class="ki-chip__bar" />
          <div>
            <div class="ki-chip__label">全部节点</div>
            <div class="ki-chip__val ki-num">{{ counts.all }}</div>
          </div>
        </div>
        <div class="ki-chip" :class="{ 'ki-chip--active': statusFilter === 'ONLINE' }" @click="statusFilter = 'ONLINE'">
          <div class="ki-chip__bar ki-chip__bar--ok" />
          <div>
            <div class="ki-chip__label">运行中</div>
            <div class="ki-chip__val ki-num">{{ counts.online }}</div>
          </div>
        </div>
        <div class="ki-chip" :class="{ 'ki-chip--active': statusFilter === 'DEGRADED' }" @click="statusFilter = 'DEGRADED'">
          <div class="ki-chip__bar ki-chip__bar--warn" />
          <div>
            <div class="ki-chip__label">降级 / 已隔离</div>
            <div class="ki-chip__val ki-num">{{ counts.degraded }}</div>
          </div>
        </div>
        <div class="ki-chip" :class="{ 'ki-chip--active': statusFilter === 'OFFLINE' }" @click="statusFilter = 'OFFLINE'">
          <div class="ki-chip__bar ki-chip__bar--danger" />
          <div>
            <div class="ki-chip__label">已离线 / 吊销</div>
            <div class="ki-chip__val ki-num">{{ counts.offline }}</div>
          </div>
        </div>
      </div>

      <div v-if="rotatedCred" class="ki-card ks-alert-card">
        <div class="ks-alert-head">
          <div class="ks-alert-title"><KeyRound :size="15" /><span>节点 {{ rotatedCred.hostname }} 新安全凭据（仅展示一次）</span></div>
          <el-button size="small" @click="copyText(rotatedCred.cred, '凭据已复制')"><Copy :size="12" /><span class="ks-gap-xs">复制凭据</span></el-button>
        </div>
        <code class="ki-mono ks-code-line">{{ rotatedCred.cred }}</code>
      </div>

      <div class="ki-card">
        <div class="ks-bar">
          <el-input v-model="keyword" placeholder="按主机名或内网 IP 检索..." clearable style="max-width: 300px" />
        </div>
        <el-table :data="filtered" size="small" empty-text="当前筛选条件下暂无主机节点，点击「接入新节点」获取一次性接入命令">
          <el-table-column label="主机名称" min-width="200">
            <template #default="{ row }">
              <button type="button" class="ks-link-btn" @click="openDetail(row)">{{ row.hostname }}</button>
              <div class="ks-sub ki-mono">{{ row.node_id }}</div>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="105">
            <template #default="{ row }">
              <span class="ki-badge" :class="statusMeta(row.status).cls">{{ statusMeta(row.status).label }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="ip_address" label="IP 地址" width="130">
            <template #default="{ row }"><span class="ki-mono">{{ row.ip_address || '-' }}</span></template>
          </el-table-column>
          <el-table-column label="实时负载 (CPU / 内存 / 磁盘)" min-width="205">
            <template #default="{ row }">
              <span v-if="row.metrics && (row.metrics.cpu_cores || row.metrics.memory_total_mb)" class="ki-mono ks-metric-text">
                {{ row.metrics.cpu_cores || 0 }}C · 内存 {{ row.metrics.memory_total_mb ? Math.round(((row.metrics.memory_used_mb || 0) / row.metrics.memory_total_mb) * 100) : 0 }}% · 盘 {{ row.metrics.disk_total_gb ? Math.round(((row.metrics.disk_used_gb || 0) / row.metrics.disk_total_gb) * 100) : 0 }}%
              </span>
              <span v-else class="ki-muted">待上报</span>
            </template>
          </el-table-column>
          <el-table-column label="最近心跳" width="115">
            <template #default="{ row }"><span class="ki-muted">{{ fmtRelative(row.last_seen_at) }}</span></template>
          </el-table-column>
          <el-table-column label="操作" width="235">
            <template #default="{ row }">
              <div class="ki-row-actions">
                <el-button size="small" @click="openDetail(row)">详情</el-button>
                <el-button size="small" :disabled="row.status === 'REVOKED'" @click="rotateCred(row)">
                  <RotateCw :size="12" /><span class="ks-gap-xs">轮换凭据</span>
                </el-button>
                <el-button v-if="row.status !== 'ISOLATED'" size="small" :disabled="row.status === 'REVOKED'" @click="setAction(row, 'isolate')">隔离</el-button>
                <el-button v-else size="small" @click="setAction(row, 'unisolate')">恢复</el-button>
              </div>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </template>

    <!-- Tab 2: Multi-Zone Relays -->
    <div v-else-if="activeTab === 'relays'" class="ki-card">
      <div class="ki-card__title"><span><Radio :size="15" class="ks-inline-icon" /> 跨隔离区中转与区域制品缓存节点 (Relay)</span></div>
      <el-table :data="relays" size="small" empty-text="暂无在线中转节点，可通过 bin/liveops-relay 启动并接入">
        <el-table-column prop="relay_name" label="中转节点名" width="170" />
        <el-table-column prop="zone" label="服务区域" width="110"><template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.zone }}</span></template></el-table-column>
        <el-table-column prop="endpoint_url" label="监听地址" min-width="200"><template #default="{ row }"><span class="ki-mono">{{ row.endpoint_url }}</span></template></el-table-column>
        <el-table-column label="CAS 命中" width="100"><template #default="{ row }"><span class="ki-num">{{ row.cas_hits || 0 }}</span></template></el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }"><span class="ki-badge" :class="row.status === 'ONLINE' ? 'ks-pill-ok' : 'ks-pill-warn'">{{ row.status }}</span></template>
        </el-table-column>
        <el-table-column label="最近心跳" width="140"><template #default="{ row }"><span class="ki-muted">{{ fmtRelative(row.last_seen_at) }}</span></template></el-table-column>
      </el-table>
    </div>

    <!-- Tab 3: Host Groups -->
    <div v-else-if="activeTab === 'groups'" class="ki-card">
      <div class="ki-card__title">
        <span>主机组列表</span>
        <el-button size="small" type="primary" @click="groupDlg = true"><Plus :size="12" /><span class="ks-gap-xs">新建主机组</span></el-button>
      </div>
      <el-table :data="hostGroups" size="small" empty-text="暂无主机组">
        <el-table-column prop="name" label="主机组名称" width="180" />
        <el-table-column prop="description" label="用途说明" min-width="200" />
        <el-table-column label="成员节点数" width="120">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue">{{ row.node_ids?.length || 0 }} 台</span></template>
        </el-table-column>
        <el-table-column label="操作" width="90">
          <template #default="{ row }">
            <el-button size="small" type="danger" plain @click="deleteHostGroup(row.group_id)"><Trash2 :size="12" /></el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 4: Exec Tasks -->
    <div v-else class="ki-card">
      <div class="ki-card__title"><span>近期边缘节点执行任务历史</span></div>
      <el-table :data="execTasks" size="small" empty-text="暂无边缘执行任务记录">
        <el-table-column prop="exec_task_id" label="任务标识" width="170"><template #default="{ row }"><span class="ki-mono">{{ row.exec_task_id }}</span></template></el-table-column>
        <el-table-column prop="node_id" label="目标节点" width="160"><template #default="{ row }"><span class="ki-mono">{{ row.node_id }}</span></template></el-table-column>
        <el-table-column label="来源 / 类型" width="170">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.caller_domain }} / {{ row.task_kind }}</span></template>
        </el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }"><span class="ki-badge" :class="statusMeta(row.status).cls">{{ statusMeta(row.status).label }}</span></template>
        </el-table-column>
        <el-table-column label="退出码 / 耗时" width="140">
          <template #default="{ row }"><span class="ki-mono">exit {{ row.exit_code }} · {{ row.duration_ms }}ms</span></template>
        </el-table-column>
        <el-table-column label="下发时间" width="140"><template #default="{ row }"><span class="ki-muted">{{ fmtRelative(row.created_at) }}</span></template></el-table-column>
      </el-table>
    </div>

    <!-- Node Detail Drawer -->
    <el-drawer v-model="drawerOpen" :title="detailNode?.hostname || '节点详情'" size="520px">
      <div v-if="detailNode" class="ks-drawer-body">
        <div class="section-title">基础信息</div>
        <div class="kv-grid">
          <div class="k">节点状态</div>
          <div><span class="ki-badge" :class="statusMeta(detailNode.status).cls">{{ statusMeta(detailNode.status).label }}</span></div>
          <div class="k">凭据版本</div>
          <div class="ki-mono">v{{ detailNode.cred_version }}</div>
          <div class="k">内网 IP</div>
          <div class="ki-mono">{{ detailNode.ip_address || '-' }}</div>
          <div class="k">系统架构</div>
          <div class="ki-mono">{{ detailNode.os_arch }}</div>
          <div class="k">Agent 版本</div>
          <div class="ki-mono">{{ detailNode.agent_version }}</div>
          <div class="k">最近心跳</div>
          <div>{{ fmtRelative(detailNode.last_seen_at) }}</div>
          <div class="k">节点标识</div>
          <div class="full ki-mono">{{ detailNode.node_id }}</div>
        </div>

        <template v-if="detailNode.metrics && (detailNode.metrics.cpu_cores || detailNode.metrics.memory_total_mb)">
          <div class="section-title">实时主机资源指标</div>
          <div class="kv-grid">
            <div class="k">操作系统</div>
            <div class="ki-mono">{{ detailNode.metrics.os_info || '-' }}</div>
            <div class="k">CPU 核心 / 1m 负载</div>
            <div class="ki-mono">{{ detailNode.metrics.cpu_cores }} 核 / {{ (detailNode.metrics.load1 || 0).toFixed(2) }}</div>
            <div class="k">内存使用 / 总量</div>
            <div class="ki-mono">{{ detailNode.metrics.memory_used_mb || 0 }} / {{ detailNode.metrics.memory_total_mb || 0 }} MB</div>
            <div class="k">磁盘使用 / 总量</div>
            <div class="ki-mono">{{ detailNode.metrics.disk_used_gb || 0 }} / {{ detailNode.metrics.disk_total_gb || 0 }} GB</div>
          </div>
        </template>

        <div class="section-title">节点标签</div>
        <div class="ks-tags">
          <span v-for="(v, k) in detailNode.labels || {}" :key="k" class="ki-badge ks-pill-blue ki-mono">{{ k }}={{ v }}</span>
          <span v-if="!detailNode.labels || Object.keys(detailNode.labels).length === 0" class="ki-muted">暂无自定义标签</span>
        </div>

        <div class="section-title">安全管控</div>
        <div class="ks-drawer-actions">
          <el-button :disabled="detailNode.status === 'REVOKED'" @click="rotateCred(detailNode)">轮换节点凭据</el-button>
          <el-button v-if="detailNode.status !== 'ISOLATED'" :disabled="detailNode.status === 'REVOKED'" @click="setAction(detailNode, 'isolate')">隔离节点</el-button>
          <el-button v-else @click="setAction(detailNode, 'unisolate')">取消隔离</el-button>
          <el-button type="danger" plain :disabled="detailNode.status === 'REVOKED'" @click="setAction(detailNode, 'revoke')">
            <ShieldAlert :size="13" /><span class="ks-gap-xs">永久吊销</span>
          </el-button>
        </div>
      </div>
    </el-drawer>

    <!-- Guided Enroll Modal -->
    <el-dialog v-model="enrollModal" title="接入新主机节点" width="580px">
      <el-form label-position="top">
        <div class="ks-form-row">
          <el-form-item label="归属可用区 / 机房标签">
            <el-input v-model="enrollZone" placeholder="例如: dc-a" />
          </el-form-item>
          <el-form-item label="令牌有效期（分钟）">
            <el-input-number v-model="enrollTTL" :min="5" :max="120" style="width: 100%" />
          </el-form-item>
        </div>
      </el-form>

      <div v-if="!issuedToken" class="ks-gen-wrap">
        <el-button type="primary" :loading="issuing" @click="generateToken">生成一次性接入指令</el-button>
      </div>

      <div v-else class="ks-cmd-section">
        <div class="ks-cmd-head">
          <span>在目标主机执行以下命令完成安全注册（一次性有效）：</span>
          <el-button size="small" @click="copyText(enrollCommand, '接入命令已复制')">
            <Copy :size="12" /><span class="ks-gap-xs">复制命令</span>
          </el-button>
        </div>
        <pre class="ks-cmd-box ki-mono">{{ enrollCommand }}</pre>
      </div>

      <template #footer>
        <el-button @click="enrollModal = false">关闭</el-button>
        <el-button v-if="issuedToken" type="primary" @click="load(); enrollModal = false">刷新节点列表</el-button>
      </template>
    </el-dialog>

    <!-- Host Group Modal -->
    <el-dialog v-model="groupDlg" title="新建执行面主机组" width="480px">
      <el-form label-position="top">
        <el-form-item label="主机组名称" required><el-input v-model="groupForm.name" placeholder="例如: 门急诊核心应用节点组" /></el-form-item>
        <el-form-item label="描述"><el-input v-model="groupForm.description" /></el-form-item>
        <el-form-item label="选择成员节点">
          <el-select v-model="groupForm.nodeIds" multiple style="width: 100%">
            <el-option v-for="n in nodes" :key="n.node_id" :label="`${n.hostname} (${n.ip_address || n.node_id})`" :value="n.node_id" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="groupDlg = false">取消</el-button>
        <el-button type="primary" @click="createHostGroup">创建主机组</el-button>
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

.ks-inline-icon {
  vertical-align: -2px;
  margin-right: 6px;
}

.ks-bar {
  margin-bottom: var(--ki-space-3);
}

.ks-link-btn {
  border: none;
  background: transparent;
  padding: 0;
  color: var(--ki-text-link);
  font-size: var(--ki-fs-body);
  font-weight: var(--ki-fw-semibold);
  cursor: pointer;
}

.ks-link-btn:hover {
  text-decoration: underline;
}

.ks-sub {
  font-size: 11px;
  color: var(--ki-text-muted);
}

.ks-metric-text {
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-secondary);
}

.ks-alert-card {
  margin-bottom: var(--ki-space-4);
  background-color: var(--ki-status-ok-subtle);
  border-color: var(--ki-status-ok-border);
}

.ks-alert-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 6px;
}

.ks-alert-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-status-ok-text);
}

.ks-code-line {
  display: block;
  overflow-wrap: anywhere;
  color: var(--ki-text-primary);
}

.ks-form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.ks-gen-wrap {
  padding: 8px 0 4px;
}

.ks-cmd-section {
  margin-top: 8px;
}

.ks-cmd-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-secondary);
  margin-bottom: 8px;
}

.ks-cmd-box {
  padding: 14px;
  border-radius: var(--ki-radius-md);
  background-color: var(--ki-bg-terminal);
  color: var(--ki-term-fg);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  margin: 0;
}

.ks-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.ks-drawer-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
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
