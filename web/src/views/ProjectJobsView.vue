<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  CheckCircle2,
  Clock,
  Cloud,
  Layers,
  Pause,
  Play,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  SkipForward,
  Square,
  Terminal,
  Trash2,
  Workflow,
  XCircle,
} from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError, newIdempotencyKey, subscribeJobTimeline } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface DeployJob {
  job_id: string
  name: string
  state: string
  cancel_requested: boolean
  version: number
  last_seq: number
  created_by: string
  created_at: string
}

interface DeployTask {
  task_id: string
  task_key: string
  name: string
  task_type: string
  state: string
  remaining: number
  attempt_no: number
  owner: string
  last_error?: string
}

interface DeployEdge {
  from_task_id: string
  to_task_id: string
  satisfied: boolean
}

interface TimelineEvent {
  seq: number
  event_type: string
  task_id?: string
  message: string
  created_at: string
}

interface JobSnapshot {
  job: DeployJob
  tasks: DeployTask[]
  edges: DeployEdge[]
  timeline?: TimelineEvent[]
  last_seq: number
}

interface DeployModelGroup {
  group_id: string
  name: string
  description: string
  nodes: Array<{ node_key: string; name: string; task_type: string }>
  edges: Array<{ from_node: string; to_node: string }>
}

interface CloudAccount {
  account_id: string
  account_name: string
  provider: string
  region: string
  endpoint: string
}

interface ResourceStack {
  stack_id: string
  stack_name: string
  account_id: string
  engine_kind: string
  status: string
  outputs?: Record<string, unknown>
}

const scope = useScopeStore()
const activeTab = ref('pipelines')
const jobs = ref<DeployJob[]>([])
const activeSnap = ref<JobSnapshot | null>(null)
const timeline = ref<TimelineEvent[]>([])
const selectedTaskId = ref<string>('')
const sseConnected = ref(false)
const loading = ref(false)
let stopSSE: (() => void) | null = null

const groups = ref<DeployModelGroup[]>([])
const cloudAccounts = ref<CloudAccount[]>([])
const stacks = ref<ResourceStack[]>([])

// Builder modal
const submitDlg = ref(false)
const buildMode = ref<'diamond' | 'branch_fail' | 'custom'>('diamond')
const jobName = ref('HIS 双区灰度发布流水线')
const customSteps = ref<Array<{ key: string; name: string; taskType: string; deps: string[]; maxRetries: number }>>([
  { key: 'check', name: '环境预检', taskType: 'CHECK', deps: [], maxRetries: 0 },
  { key: 'deploy-a', name: 'A 区更新', taskType: 'SYNC', deps: ['check'], maxRetries: 1 },
  { key: 'verify', name: '探活验收', taskType: 'VERIFY', deps: ['deploy-a'], maxRetries: 0 },
])

// Cloud Account & Stack modals
const accDlg = ref(false)
const accForm = ref({ accountName: '', provider: 'k8s', region: 'cn-east-1', endpoint: 'https://k8s.hospital.local:6443', credentials: '' })
const stackDlg = ref(false)
const stackForm = ref({ stack_name: '', account_id: '', engine_kind: 'terraform', template_body: '{"resource":{"namespace":"his-prod"}}' })

const pipelineStages = computed<DeployTask[][]>(() => {
  if (!activeSnap.value) return []
  const tasks = activeSnap.value.tasks || []
  const edges = activeSnap.value.edges || []
  const byId = new Map(tasks.map((t) => [t.task_id, t]))
  const inDeg = new Map<string, number>()
  const adj = new Map<string, string[]>()
  for (const t of tasks) {
    inDeg.set(t.task_id, 0)
    adj.set(t.task_id, [])
  }
  for (const e of edges) {
    inDeg.set(e.to_task_id, (inDeg.get(e.to_task_id) || 0) + 1)
    adj.get(e.from_task_id)?.push(e.to_task_id)
  }
  const stages: DeployTask[][] = []
  let wave = tasks.filter((t) => (inDeg.get(t.task_id) || 0) === 0).map((t) => t.task_id)
  const placed = new Set<string>()
  while (wave.length > 0) {
    stages.push(wave.map((id) => byId.get(id)!).filter(Boolean))
    const nextWave: string[] = []
    for (const u of wave) {
      placed.add(u)
      for (const v of adj.get(u) || []) {
        const d = (inDeg.get(v) || 1) - 1
        inDeg.set(v, d)
        if (d === 0) nextWave.push(v)
      }
    }
    wave = nextWave
  }
  const leftovers = tasks.filter((t) => !placed.has(t.task_id))
  if (leftovers.length > 0) stages.push(leftovers)
  return stages
})

const filteredTimeline = computed(() => {
  if (!selectedTaskId.value) return timeline.value
  return timeline.value.filter((ev) => !ev.task_id || ev.task_id === selectedTaskId.value)
})

function stateText(st: string) {
  const m: Record<string, string> = {
    SUCCEEDED: '已完成',
    RUNNING: '执行中',
    PAUSED: '已暂停',
    RECONCILING: '核对中',
    READY: '待调度',
    PENDING: '等待前置',
    FAILED: '失败',
    CANCELLED: '已取消',
    SKIPPED: '已跳过',
    ROLLED_BACK: '已回滚',
    ACTIVE: '已生效',
    APPLIED: '已生效',
    DRAFT: '草稿',
  }
  return m[st] || st
}

function statePill(state: string) {
  if (state === 'SUCCEEDED' || state === 'APPLIED' || state === 'ACTIVE') return 'ks-pill-ok'
  if (state === 'FAILED') return 'ks-pill-danger'
  if (state === 'CANCELLED' || state === 'SKIPPED' || state === 'PAUSED' || state === 'ROLLED_BACK') return 'ks-pill-warn'
  return 'ks-pill-blue'
}

function fmtShortTime(iso: string) {
  if (!iso) return ''
  return new Date(iso).toLocaleTimeString('zh-CN', { hour12: false })
}

function closeStream() {
  if (stopSSE) {
    stopSSE()
    stopSSE = null
  }
  sseConnected.value = false
}

async function loadAll() {
  loading.value = true
  try {
    const [jRes, gRes, aRes, sRes] = await Promise.all([
      api.get<{ items: DeployJob[] }>('/api/v1/deploy/jobs?limit=30'),
      api.get<{ items: DeployModelGroup[] }>('/api/v1/deploy/groups'),
      api.get<{ items: CloudAccount[] }>('/api/v1/deploy/cloud-accounts'),
      api.get<{ items: ResourceStack[] }>('/api/v1/deploy/stacks'),
    ])
    jobs.value = jRes.data.items || []
    groups.value = gRes.data.items || []
    cloudAccounts.value = aRes.data.items || []
    stacks.value = sRes.data.items || []
    if (!stackForm.value.account_id && cloudAccounts.value.length > 0) {
      stackForm.value.account_id = cloudAccounts.value[0].account_id
    }
    if (jobs.value.length > 0) {
      const target = jobs.value.find((j) => j.job_id === activeSnap.value?.job.job_id) || jobs.value[0]
      await openJob(target.job_id)
    }
  } finally {
    loading.value = false
  }
}

async function openJob(jobId: string) {
  closeStream()
  selectedTaskId.value = ''
  const { data } = await api.get<JobSnapshot>(`/api/v1/deploy/jobs/${jobId}?timeline=true`)
  activeSnap.value = data
  timeline.value = data.timeline || []

  if (!['SUCCEEDED', 'FAILED', 'CANCELLED', 'ROLLED_BACK'].includes(data.job.state)) {
    sseConnected.value = true
    stopSSE = subscribeJobTimeline(jobId, data.last_seq, {
      onEvent: (seq, _evType, evData) => {
        if (!timeline.value.some((t) => t.seq === seq)) {
          timeline.value.push(evData as unknown as TimelineEvent)
        }
        void refreshSnapshotQuiet(jobId)
      },
      onResetRequired: () => void openJob(jobId),
      onError: () => {
        sseConnected.value = false
      },
    })
  }
}

async function refreshSnapshotQuiet(jobId: string) {
  try {
    const { data } = await api.get<JobSnapshot>(`/api/v1/deploy/jobs/${jobId}?timeline=false`)
    activeSnap.value = data
    const idx = jobs.value.findIndex((j) => j.job_id === jobId)
    if (idx >= 0) jobs.value[idx] = data.job
    if (['SUCCEEDED', 'FAILED', 'CANCELLED', 'ROLLED_BACK'].includes(data.job.state)) closeStream()
  } catch {
    // ignore transient poll
  }
}

async function submitJob() {
  let payload: Record<string, unknown>
  if (buildMode.value === 'diamond') {
    payload = {
      name: jobName.value,
      projectId: scope.projectId || 'prod-clinical',
      explicitGraph: true,
      tasks: [
        { key: 'preflight', name: '配置与环境预检', taskType: 'CHECK', payload: { delayMs: 260 } },
        { key: 'zone-a', name: 'A 区灰度发布', taskType: 'SYNC', payload: { delayMs: 360 } },
        { key: 'zone-b', name: 'B 区灰度发布', taskType: 'SYNC', payload: { delayMs: 420 } },
        { key: 'verify-all', name: '全链路健康验收', taskType: 'VERIFY', payload: { delayMs: 220 } },
      ],
      edges: [
        { from: 'preflight', to: 'zone-a' },
        { from: 'preflight', to: 'zone-b' },
        { from: 'zone-a', to: 'verify-all' },
        { from: 'zone-b', to: 'verify-all' },
      ],
    }
  } else if (buildMode.value === 'branch_fail') {
    payload = {
      name: `${jobName.value}（容错隔离演练）`,
      projectId: scope.projectId || 'prod-clinical',
      explicitGraph: true,
      tasks: [
        { key: 'fault-node', name: '故障注入节点', taskType: 'CHECK', maxRetries: 1, payload: { delayMs: 200, simulateFail: true } },
        { key: 'downstream', name: '受影响下游步骤', taskType: 'SYNC', payload: { delayMs: 180 } },
        { key: 'healthy-branch', name: '独立健康业务分支', taskType: 'VERIFY', payload: { delayMs: 320 } },
      ],
      edges: [{ from: 'fault-node', to: 'downstream' }],
    }
  } else {
    const edges: Array<{ from: string; to: string }> = []
    for (const s of customSteps.value) {
      for (const dep of s.deps) {
        if (dep) edges.push({ from: dep, to: s.key })
      }
    }
    payload = {
      name: jobName.value,
      projectId: scope.projectId || 'prod-clinical',
      explicitGraph: true,
      tasks: customSteps.value.map((s) => ({
        key: s.key,
        name: s.name,
        taskType: s.taskType,
        maxRetries: s.maxRetries,
        payload: { delayMs: 260 },
      })),
      edges,
    }
  }

  try {
    const res = await api.post<JobSnapshot>('/api/v1/deploy/jobs', payload, {
      idempotencyKey: newIdempotencyKey('release'),
    })
    ElMessage.success('发布作业已提交，后台调度引擎正在执行')
    submitDlg.value = false
    activeTab.value = 'pipelines'
    await loadAll()
    await openJob(res.data.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function pauseActiveJob() {
  if (!activeSnap.value) return
  try {
    await api.post(`/api/v1/deploy/jobs/${activeSnap.value.job.job_id}/pause`)
    ElMessage.warning('发布作业已暂停，等待人工恢复')
    await openJob(activeSnap.value.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function resumeActiveJob() {
  if (!activeSnap.value) return
  try {
    await api.post(`/api/v1/deploy/jobs/${activeSnap.value.job.job_id}/resume`)
    ElMessage.success('发布作业已恢复调度')
    await openJob(activeSnap.value.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function rollbackActiveJob() {
  if (!activeSnap.value) return
  try {
    const { data } = await api.post<JobSnapshot>(`/api/v1/deploy/jobs/${activeSnap.value.job.job_id}/rollback`)
    ElMessage.warning('已生成反向拓扑回滚流水线')
    await loadAll()
    await openJob(data.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function cancelActiveJob() {
  if (!activeSnap.value) return
  try {
    await api.post(
      `/api/v1/deploy/jobs/${activeSnap.value.job.job_id}/cancel`,
      { reason: 'user-cancelled' },
      { ifMatch: activeSnap.value.job.version, idempotencyKey: newIdempotencyKey('cancel') }
    )
    ElMessage.warning('已中止未开始的后续阶段')
    await openJob(activeSnap.value.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runGroup(g: DeployModelGroup) {
  try {
    const { data } = await api.post<JobSnapshot>(`/api/v1/deploy/groups/${g.group_id}/run`, {}, { idempotencyKey: newIdempotencyKey('grp') })
    ElMessage.success(`编排组「${g.name}」已启动执行`)
    activeTab.value = 'pipelines'
    await loadAll()
    await openJob(data.job.job_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function createCloudAccount() {
  try {
    await api.post('/api/v1/deploy/cloud-accounts', accForm.value)
    ElMessage.success('多云账号已加密登记')
    accDlg.value = false
    accForm.value = { accountName: '', provider: 'k8s', region: 'cn-east-1', endpoint: 'https://k8s.hospital.local:6443', credentials: '' }
    await loadAll()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function createStack() {
  try {
    await api.post('/api/v1/deploy/stacks', stackForm.value)
    ElMessage.success('基础设施资源栈已创建')
    stackDlg.value = false
    await loadAll()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function applyStack(stackId: string) {
  try {
    await api.post(`/api/v1/deploy/stacks/${stackId}/apply`)
    ElMessage.success('资源栈编排已执行生效')
    await loadAll()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

onMounted(loadAll)
onBeforeUnmount(closeStream)
watch(() => [scope.tenantId, scope.appId], loadAll)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      title="发布编排与云资源栈"
      description="编排多阶段并发发布流水线，支持暂停/恢复/反向回滚与实时日志追踪，同时纳管可复用编排组与多云基础设施资源栈。"
      :icon="Workflow"
      :badge="sseConnected ? '实时日志连接中' : `${jobs.length} 次发布记录`"
      :tabs="[
        { key: 'pipelines', label: '发布流水线执行', count: jobs.length },
        { key: 'groups', label: '标准编排组模板', count: groups.length },
        { key: 'cloud', label: '多云账号与资源栈', count: stacks.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="loadAll"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button v-if="activeTab === 'cloud'" @click="accDlg = true"><Cloud :size="14" /><span class="ks-gap">新增云账号</span></el-button>
        <el-button v-if="activeTab === 'cloud'" type="primary" @click="stackDlg = true"><Plus :size="14" /><span class="ks-gap">新建资源栈</span></el-button>
        <el-button v-else type="primary" data-testid="submit-dag-btn" @click="submitDlg = true">
          <Play :size="14" /><span class="ks-gap">发起发布作业</span>
        </el-button>
      </template>
    </KsBanner>

    <!-- Tab 1: Pipeline Execution & Live SSE Console -->
    <div v-if="activeTab === 'pipelines'" class="ks-split">
      <div class="ki-card">
        <div class="ki-card__title"><span>发布记录</span></div>
        <div class="ks-job-list">
          <button
            v-for="j in jobs"
            :key="j.job_id"
            type="button"
            class="ks-job-item"
            :class="{ 'is-active': activeSnap?.job.job_id === j.job_id }"
            @click="openJob(j.job_id)"
          >
            <div class="ks-job-item__top">
              <span class="ks-job-item__name">{{ j.name }}</span>
              <span class="ki-badge" :class="statePill(j.state)">{{ stateText(j.state) }}</span>
            </div>
            <div class="ks-job-item__meta">
              <span>发起人: {{ j.created_by }}</span>
              <span>{{ fmtShortTime(j.created_at) }}</span>
            </div>
          </button>
        </div>
      </div>

      <div v-if="activeSnap" class="ks-detail-col">
        <div class="ki-card">
          <div class="ki-card__title">
            <div>
              <span>{{ activeSnap.job.name }}</span>
              <span class="ki-badge ks-ml" :class="statePill(activeSnap.job.state)">{{ stateText(activeSnap.job.state) }}</span>
            </div>
            <div class="ki-row-actions">
              <el-button v-if="['RUNNING', 'PENDING'].includes(activeSnap.job.state)" size="small" @click="pauseActiveJob">
                <Pause :size="12" /><span class="ks-gap-xs">暂停</span>
              </el-button>
              <el-button v-if="activeSnap.job.state === 'PAUSED'" size="small" type="primary" @click="resumeActiveJob">
                <Play :size="12" /><span class="ks-gap-xs">继续</span>
              </el-button>
              <el-button v-if="['SUCCEEDED', 'FAILED'].includes(activeSnap.job.state)" size="small" @click="rollbackActiveJob">
                <RotateCcw :size="12" /><span class="ks-gap-xs">反向回滚</span>
              </el-button>
              <el-button
                v-if="!['SUCCEEDED', 'FAILED', 'CANCELLED', 'ROLLED_BACK'].includes(activeSnap.job.state)"
                size="small"
                type="danger"
                plain
                @click="cancelActiveJob"
              >
                <Square :size="12" /><span class="ks-gap-xs">中止发布</span>
              </el-button>
            </div>
          </div>

          <div class="ks-pipeline-flow">
            <template v-for="(stage, sIdx) in pipelineStages" :key="sIdx">
              <div class="ks-stage-col">
                <div class="ks-stage-col__label">阶段 {{ sIdx + 1 }}</div>
                <div class="ks-stage-nodes">
                  <button
                    v-for="task in stage"
                    :key="task.task_id"
                    type="button"
                    class="ks-step-card"
                    :class="[
                      `is-${task.state.toLowerCase()}`,
                      { 'is-selected': selectedTaskId === task.task_id },
                    ]"
                    @click="selectedTaskId = selectedTaskId === task.task_id ? '' : task.task_id"
                  >
                    <div class="ks-step-card__head">
                      <CheckCircle2 v-if="task.state === 'SUCCEEDED'" :size="15" class="ks-step-icon--ok" />
                      <XCircle v-else-if="task.state === 'FAILED'" :size="15" class="ks-step-icon--err" />
                      <SkipForward v-else-if="task.state === 'SKIPPED'" :size="15" class="ks-step-icon--warn" />
                      <Clock v-else :size="15" class="ks-step-icon--run" />
                      <span class="ks-step-card__name">{{ task.name }}</span>
                    </div>
                    <div class="ks-step-card__meta">
                      <span>{{ stateText(task.state) }}</span>
                      <span v-if="task.attempt_no > 1">重试 #{{ task.attempt_no }}</span>
                    </div>
                  </button>
                </div>
              </div>
              <div v-if="sIdx < pipelineStages.length - 1" class="ks-stage-arrow">→</div>
            </template>
          </div>
        </div>

        <div class="ki-card ks-term-card">
          <div class="ks-term-head">
            <div class="ks-term-title">
              <Terminal :size="14" />
              <span>实时执行日志</span>
              <span v-if="selectedTaskId" class="ks-term-filter">
                已按选中步骤筛选
                <button type="button" class="ks-term-clear" @click="selectedTaskId = ''">显示全部</button>
              </span>
            </div>
            <div v-if="sseConnected" class="ks-live-pill">
              <Radio :size="12" />
              <span>实时推送中</span>
            </div>
          </div>

          <div class="ks-terminal ki-mono">
            <div v-for="ev in filteredTimeline" :key="ev.seq" class="ks-log-line">
              <span class="ks-log-time">{{ fmtShortTime(ev.created_at) }}</span>
              <span class="ks-log-tag">[{{ ev.event_type }}]</span>
              <span class="ks-log-msg">{{ ev.message }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Tab 2: Standard Reusable Model Groups -->
    <div v-else-if="activeTab === 'groups'" class="ki-card">
      <div class="ki-card__title"><span><Layers :size="15" class="ks-inline-icon" /> 预置与应用编排组（支持跨节点参数传递与一键触发）</span></div>
      <el-table :data="groups" size="small" empty-text="暂无编排组模板">
        <el-table-column prop="name" label="编排组名称" width="220" />
        <el-table-column prop="description" label="说明" min-width="200" />
        <el-table-column label="拓扑规模" width="140">
          <template #default="{ row }">
            <span class="ki-badge ks-pill-blue">{{ row.nodes?.length || 0 }} 节点 · {{ row.edges?.length || 0 }} 依赖</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="130">
          <template #default="{ row }">
            <el-button size="small" type="primary" @click="runGroup(row)"><Play :size="12" /><span class="ks-gap-xs">一键运行</span></el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 3: Multi-Cloud Accounts & Resource Stacks -->
    <div v-else class="ks-detail-col">
      <div class="ki-card">
        <div class="ki-card__title">
          <span><Cloud :size="15" class="ks-inline-icon" /> 多云 / 集群凭据账号 ({{ cloudAccounts.length }})</span>
          <el-button size="small" @click="accDlg = true"><Plus :size="12" /><span class="ks-gap-xs">登记云账号</span></el-button>
        </div>
        <el-table :data="cloudAccounts" size="small" empty-text="暂无已登记云账号">
          <el-table-column prop="account_name" label="账号名称" width="180" />
          <el-table-column prop="provider" label="云厂商 / 平台" width="120"><template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.provider }}</span></template></el-table-column>
          <el-table-column prop="region" label="地域" width="120" />
          <el-table-column prop="endpoint" label="接入地址" min-width="220"><template #default="{ row }"><span class="ki-mono">{{ row.endpoint }}</span></template></el-table-column>
        </el-table>
      </div>

      <div class="ki-card">
        <div class="ki-card__title">
          <span>基础设施资源栈 ({{ stacks.length }})</span>
          <el-button size="small" type="primary" @click="stackDlg = true"><Plus :size="12" /><span class="ks-gap-xs">新建资源栈</span></el-button>
        </div>
        <el-table :data="stacks" size="small" empty-text="暂无资源栈">
          <el-table-column prop="stack_name" label="资源栈名称" min-width="180" />
          <el-table-column prop="engine_kind" label="编排引擎" width="130"><template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.engine_kind }}</span></template></el-table-column>
          <el-table-column label="状态" width="110">
            <template #default="{ row }"><span class="ki-badge" :class="statePill(row.status)">{{ stateText(row.status) }}</span></template>
          </el-table-column>
          <el-table-column label="操作" width="120">
            <template #default="{ row }">
              <el-button size="small" type="primary" plain @click="applyStack(row.stack_id)">执行编排</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <!-- Pipeline Builder Modal -->
    <el-dialog v-model="submitDlg" title="发起新发布作业" width="580px">
      <el-form label-position="top">
        <el-form-item label="发布作业名称" required><el-input v-model="jobName" /></el-form-item>
        <el-form-item label="选择编排模式">
          <el-radio-group v-model="buildMode">
            <el-radio-button value="diamond">双区并发灰度</el-radio-button>
            <el-radio-button value="branch_fail">容错隔离演练</el-radio-button>
            <el-radio-button value="custom">自定义多阶段</el-radio-button>
          </el-radio-group>
        </el-form-item>

        <div v-if="buildMode === 'diamond'" class="ks-preset-desc">
          自动按 3 阶段编排：<strong>配置预检 → A/B 双区并发发布 → 全链路探活验收</strong>，双区全部完成后自动汇聚验收。
        </div>
        <div v-else-if="buildMode === 'branch_fail'" class="ks-preset-desc">
          演练单分支异常重试与下游自动跳过，同时保障独立健康业务分支继续完成不受影响。
        </div>
        <div v-else class="ks-custom-builder">
          <div class="ks-builder-head">
            <span>自定义发布步骤</span>
            <el-button
              size="small"
              @click="customSteps.push({ key: `step-${customSteps.length + 1}`, name: `步骤 ${customSteps.length + 1}`, taskType: 'SYNC', deps: [], maxRetries: 0 })"
            >
              <Plus :size="12" /><span class="ks-gap-xs">添加步骤</span>
            </el-button>
          </div>
          <div v-for="(st, idx) in customSteps" :key="idx" class="ks-builder-row">
            <el-input v-model="st.key" size="small" placeholder="标识" style="width: 110px" />
            <el-input v-model="st.name" size="small" placeholder="步骤名称" style="flex: 1" />
            <el-select v-model="st.deps" multiple collapse-tags size="small" placeholder="前置依赖" style="width: 160px">
              <el-option v-for="other in customSteps.filter((x) => x.key !== st.key)" :key="other.key" :label="other.name" :value="other.key" />
            </el-select>
            <el-button size="small" type="danger" plain :disabled="customSteps.length <= 1" @click="customSteps.splice(idx, 1)">
              <Trash2 :size="12" />
            </el-button>
          </div>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="submitDlg = false">取消</el-button>
        <el-button type="primary" data-testid="confirm-submit-dag" @click="submitJob">立即启动发布</el-button>
      </template>
    </el-dialog>

    <!-- Cloud Account Modal -->
    <el-dialog v-model="accDlg" title="登记多云 / 集群凭据账号" width="480px">
      <el-form label-position="top">
        <el-form-item label="账号名称" required><el-input v-model="accForm.accountName" placeholder="例如: 生产 Kubernetes 集群" /></el-form-item>
        <el-form-item label="平台类型">
          <el-select v-model="accForm.provider" style="width: 100%">
            <el-option label="Kubernetes (k8s)" value="k8s" />
            <el-option label="阿里云 (aliyun)" value="aliyun" />
            <el-option label="华为云 (huaweicloud)" value="huaweicloud" />
            <el-option label="AWS (aws)" value="aws" />
          </el-select>
        </el-form-item>
        <el-form-item label="地域"><el-input v-model="accForm.region" /></el-form-item>
        <el-form-item label="接入端点"><el-input v-model="accForm.endpoint" /></el-form-item>
        <el-form-item label="加密访问凭据 (AK/SK 或 Token)" required><el-input v-model="accForm.credentials" type="password" show-password /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="accDlg = false">取消</el-button>
        <el-button type="primary" @click="createCloudAccount">加密保存</el-button>
      </template>
    </el-dialog>

    <!-- Resource Stack Modal -->
    <el-dialog v-model="stackDlg" title="新建云资源栈" width="520px">
      <el-form label-position="top">
        <el-form-item label="资源栈名称" required><el-input v-model="stackForm.stack_name" placeholder="例如: his-prod-vpc-stack" /></el-form-item>
        <el-form-item label="关联云账号" required>
          <el-select v-model="stackForm.account_id" style="width: 100%">
            <el-option v-for="a in cloudAccounts" :key="a.account_id" :label="`${a.account_name} (${a.provider})`" :value="a.account_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="编排引擎">
          <el-select v-model="stackForm.engine_kind" style="width: 100%">
            <el-option label="Terraform" value="terraform" />
            <el-option label="CSB ROS" value="csb_ros" />
            <el-option label="K8s Manifest" value="k8s_manifest" />
          </el-select>
        </el-form-item>
        <el-form-item label="模板正文 (JSON / YAML)" required>
          <el-input v-model="stackForm.template_body" type="textarea" :rows="5" class="ki-mono" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="stackDlg = false">取消</el-button>
        <el-button type="primary" @click="createStack">保存资源栈</el-button>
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
  grid-template-columns: 290px minmax(0, 1fr);
  gap: var(--ki-space-4);
  align-items: start;
}

@media (max-width: 1024px) {
  .ks-split {
    grid-template-columns: 1fr;
  }
}

.ks-detail-col {
  display: flex;
  flex-direction: column;
  gap: var(--ki-space-4);
  min-width: 0;
}

.ks-job-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ks-job-item {
  padding: 12px;
  border-radius: var(--ki-radius-md);
  border: 1px solid var(--ki-border-subtle);
  background-color: var(--ki-bg-subtle);
  text-align: left;
  cursor: pointer;
}

.ks-job-item.is-active {
  border-color: var(--ki-brand);
  background-color: var(--ki-sider-active-bg);
}

.ks-job-item__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.ks-job-item__name {
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
  font-size: var(--ki-fs-sm);
}

.ks-job-item__meta {
  display: flex;
  justify-content: space-between;
  margin-top: 6px;
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-muted);
}

.ks-pipeline-flow {
  display: flex;
  align-items: stretch;
  gap: 12px;
  overflow-x: auto;
  padding: 6px 2px 4px;
}

.ks-stage-col {
  min-width: 190px;
  padding: 12px;
  border-radius: var(--ki-radius-md);
  background-color: var(--ki-bg-subtle);
  border: 1px solid var(--ki-border-subtle);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.ks-stage-col__label {
  font-size: var(--ki-fs-xs);
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-muted);
}

.ks-stage-nodes {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ks-step-card {
  padding: 10px 12px;
  border-radius: var(--ki-radius-md);
  background-color: var(--ki-bg-surface);
  border: 1px solid var(--ki-border-default);
  text-align: left;
  cursor: pointer;
  transition: border-color var(--ki-dur-fast) var(--ki-ease),
    box-shadow var(--ki-dur-fast) var(--ki-ease);
}

.ks-step-card:hover,
.ks-step-card.is-selected {
  border-color: var(--ki-brand);
  box-shadow: var(--ki-shadow-hover);
}

.ks-step-card.is-succeeded {
  border-left: 3px solid var(--ki-status-ok);
}

.ks-step-card.is-failed {
  border-left: 3px solid var(--ki-status-danger);
}

.ks-step-card.is-skipped {
  border-left: 3px solid var(--ki-status-warn);
}

.ks-step-card__head {
  display: flex;
  align-items: center;
  gap: 7px;
}

.ks-step-icon--ok {
  color: var(--ki-status-ok-text);
  flex: none;
}

.ks-step-icon--err {
  color: var(--ki-status-danger-text);
  flex: none;
}

.ks-step-icon--warn {
  color: var(--ki-status-warn-text);
  flex: none;
}

.ks-step-icon--run {
  color: var(--ki-status-running-text);
  flex: none;
}

.ks-step-card__name {
  font-size: var(--ki-fs-sm);
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
}

.ks-step-card__meta {
  display: flex;
  justify-content: space-between;
  margin-top: 4px;
  font-size: 11px;
  color: var(--ki-text-muted);
}

.ks-stage-arrow {
  display: flex;
  align-items: center;
  color: var(--ki-border-strong);
  font-size: 18px;
  font-weight: var(--ki-fw-bold);
}

.ks-term-card {
  padding: 0;
  overflow: hidden;
}

.ks-term-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 18px;
  border-bottom: 1px solid var(--ki-border-subtle);
}

.ks-term-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: var(--ki-fs-sub);
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
}

.ks-term-filter {
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-muted);
  font-weight: var(--ki-fw-regular);
}

.ks-term-clear {
  border: none;
  background: transparent;
  color: var(--ki-text-link);
  cursor: pointer;
  margin-left: 4px;
}

.ks-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: var(--ki-fs-xs);
  color: var(--ki-status-ok-text);
  font-weight: var(--ki-fw-semibold);
}

.ks-terminal {
  padding: 14px 18px;
  background-color: var(--ki-bg-terminal);
  color: var(--ki-term-fg);
  max-height: 290px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.ks-log-line {
  display: flex;
  gap: 10px;
  font-size: 12px;
  line-height: 1.55;
}

.ks-log-time {
  color: var(--ki-ansi-8);
  flex: none;
}

.ks-log-tag {
  color: var(--ki-ansi-2);
  flex: none;
}

.ks-log-msg {
  color: var(--ki-term-fg);
  overflow-wrap: anywhere;
}

.ks-preset-desc {
  padding: 12px 14px;
  border-radius: var(--ki-radius-md);
  background-color: var(--ki-bg-subtle);
  border: 1px solid var(--ki-border-subtle);
  font-size: var(--ki-fs-sm);
  color: var(--ki-text-secondary);
}

.ks-custom-builder {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ks-builder-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--ki-fs-sm);
  font-weight: var(--ki-fw-semibold);
}

.ks-builder-row {
  display: flex;
  align-items: center;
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
