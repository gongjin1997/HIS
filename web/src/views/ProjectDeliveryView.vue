<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  CheckCircle2,
  FileCode2,
  Layers,
  Play,
  Plus,
  RefreshCw,
  Rocket,
  RotateCw,
  ShieldCheck,
  SlidersHorizontal,
  Square,
  Trash2,
} from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface IaCModel {
  iac_model_id: string
  model_name: string
  source_kind: string
  latest_version: string
  template_body: string
  description: string
  updated_at: string
}

interface ServiceSpec {
  spec_id: string
  service_name: string
  template_match: string
  param_prefix: string
  cpu_apply_milli: number
  cpu_limit_milli: number
  mem_apply_mi: number
  mem_limit_mi: number
  replicas: number
}

interface ResolvedParam {
  key: string
  value: string
  source: string
  secret: boolean
  overridden: boolean
}

interface CertParameter {
  cert_id: string
  cert_key: string
  subject_cn: string
  issuer_cn: string
  serial_hex: string
  expires_at: string
  days_remaining: number
  alert_level: string
}

interface KittingRuleset {
  ruleset_id: string
  ruleset_name: string
  description: string
  rules: Array<{ rule_name: string; artifact_key: string; path_pattern: string; target_type: string }>
}

interface KittingResolvedItem {
  rule_name: string
  artifact_key: string
  rendered_path: string
  target_type: string
  matched_file_id?: string
  verified: boolean
}

interface DeliveryTask {
  task_id: string
  service_name: string
  seq_order: number
  batch_no: number
  pause_after: boolean
  stage: string
  status: string
  dialing_url?: string
  error_message?: string
  retry_count: number
}

interface DeliveryProject {
  delivery_id: string
  release_name: string
  release_type: string
  release_version: string
  env_tier: string
  schedule_mode: string
  status: string
  orc_ticket_no?: string
  preflight?: { passed: boolean; issues: string[]; expiring_certs: string[] }
  tasks?: DeliveryTask[]
  created_by: string
  created_at: string
}

const scope = useScopeStore()
const activeTab = ref('projects')
const loading = ref(false)

const projects = ref<DeliveryProject[]>([])
const activeProj = ref<DeliveryProject | null>(null)
const iacModels = ref<IaCModel[]>([])
const specs = ref<ServiceSpec[]>([])
const certs = ref<CertParameter[]>([])
const rulesets = ref<KittingRuleset[]>([])

// 3-Level Merge Previewer
const mergeEnv = ref('prod')
const mergeService = ref('order-core')
const mergedParams = ref<ResolvedParam[]>([])

// Kitting resolver
const resolveRulesetId = ref('')
const resolveVersion = ref('v2.4.0')
const resolveArch = ref('amd64')
const resolvedKitting = ref<KittingResolvedItem[]>([])

// Modals
const projDlg = ref(false)
const projForm = ref({
  releaseName: 'HIS 门诊核心版本升级',
  releaseType: 'UPGRADE',
  releaseVersion: 'v2.4.0',
  envTier: 'uat',
  scheduleMode: 'M2',
  orcTicketNo: '',
  services: [
    { serviceName: 'his-emr-api', batchNo: 1, pauseAfter: true, dialingUrl: '' },
    { serviceName: 'his-order-worker', batchNo: 2, pauseAfter: false, dialingUrl: '' },
  ],
})

const iacDlg = ref(false)
const iacForm = ref({
  modelName: '',
  sourceKind: 'iac_ros',
  description: '',
  templateBody: 'apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: his-service\nspec:\n  replicas: 2\n',
})

const specDlg = ref(false)
const specForm = ref({
  serviceName: 'his-emr-api',
  templateMatch: 'emr-deployment.yaml',
  paramPrefix: 'emr',
  cpuApply: '500m',
  cpuLimit: '2',
  memApply: '512Mi',
  memLimit: '2Gi',
  replicas: 2,
})

const certDlg = ref(false)
const certForm = ref({ certKey: '', certPem: '' })

function statusLabel(st: string) {
  const m: Record<string, string> = {
    CREATED: '待发起',
    PREPARING: '预检中',
    DEPLOYING: '交付中',
    PAUSED: '审批暂停',
    SUCCEEDED: '已完成',
    FAILED: '异常中断',
    CANCELLED: '已取消',
    PENDING: '等待中',
    RUNNING: '执行中',
    POLLING: '状态拨测中',
  }
  return m[st] || st
}

function statusPill(st: string) {
  if (st === 'SUCCEEDED' || st === 'OK') return 'ks-pill-ok'
  if (st === 'FAILED' || st === 'EXPIRED' || st === 'CRITICAL') return 'ks-pill-danger'
  if (st === 'PAUSED' || st === 'WARNING' || st === 'CANCELLED') return 'ks-pill-warn'
  return 'ks-pill-blue'
}

function stageLabel(st: string) {
  const m: Record<string, string> = {
    DEPLOY: '部署下发',
    START_CHECK: '启动探活',
    DIALING_TEST: '业务拨测',
    DONE: '交付就绪',
  }
  return m[st] || st
}

function fmtDate(iso: string) {
  if (!iso) return '-'
  return new Date(iso).toLocaleDateString('zh-CN')
}

async function load() {
  loading.value = true
  try {
    const [pRes, mRes, sRes, cRes, kRes] = await Promise.all([
      api.get<{ items: DeliveryProject[] }>('/api/v1/delivery/projects'),
      api.get<{ items: IaCModel[] }>('/api/v1/delivery/iac-models'),
      api.get<{ items: ServiceSpec[] }>('/api/v1/delivery/specs'),
      api.get<{ items: CertParameter[] }>('/api/v1/delivery/certs'),
      api.get<{ items: KittingRuleset[] }>('/api/v1/delivery/kitting/rulesets'),
    ])
    projects.value = pRes.data.items || []
    iacModels.value = mRes.data.items || []
    specs.value = sRes.data.items || []
    certs.value = cRes.data.items || []
    rulesets.value = kRes.data.items || []
    if (projects.value.length > 0) {
      const target = projects.value.find((p) => p.delivery_id === activeProj.value?.delivery_id) || projects.value[0]
      await openProject(target.delivery_id)
    } else {
      activeProj.value = null
    }
    if (!resolveRulesetId.value && rulesets.value.length > 0) {
      resolveRulesetId.value = rulesets.value[0].ruleset_id
    }
    await loadMergedParams()
  } finally {
    loading.value = false
  }
}

async function openProject(id: string) {
  const { data } = await api.get<DeliveryProject>(`/api/v1/delivery/projects/${id}`)
  activeProj.value = data
}

async function loadMergedParams() {
  try {
    const { data } = await api.get<{ parameters: ResolvedParam[] }>(
      `/api/v1/delivery/parameters/merged?env=${encodeURIComponent(mergeEnv.value)}&serviceName=${encodeURIComponent(mergeService.value)}`
    )
    mergedParams.value = data.parameters || []
  } catch {
    mergedParams.value = []
  }
}

async function createDeliveryProject() {
  try {
    const { data } = await api.post<DeliveryProject>('/api/v1/delivery/projects', projForm.value)
    ElMessage.success('版本交付单已创建')
    projDlg.value = false
    await load()
    await openProject(data.delivery_id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function preflightProject(id: string) {
  try {
    const { data } = await api.post<{ passed: boolean; issues: string[] }>(`/api/v1/delivery/projects/${id}/preflight`)
    if (data.passed) ElMessage.success('交付前检查全部通过，可立即启动')
    else ElMessage.warning(`预检发现 ${data.issues?.length || 0} 项待处理风险`)
    await openProject(id)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function startProject(proj: DeliveryProject) {
  try {
    await api.post(`/api/v1/delivery/projects/${proj.delivery_id}/start`, { orcTicketNo: proj.orc_ticket_no || '' })
    ElMessage.success('交付调度已启动，后台将按所选分批策略顺序推进')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function resumeProject(id: string) {
  try {
    await api.post(`/api/v1/delivery/projects/${id}/resume`)
    ElMessage.success('已放行审批暂停点，继续下一批服务交付')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function cancelProject(id: string) {
  try {
    await api.post(`/api/v1/delivery/projects/${id}/cancel`)
    ElMessage.warning('已中止当前交付单')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function retryTask(deliveryId: string, taskId: string) {
  try {
    await api.post(`/api/v1/delivery/projects/${deliveryId}/tasks/${taskId}/retry`)
    ElMessage.success('已重新调度失败服务')
    await openProject(deliveryId)
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function saveIaCModel() {
  try {
    await api.post('/api/v1/delivery/iac-models', iacForm.value)
    ElMessage.success('IaC 编排模板已保存并自动递增语义化版本')
    iacDlg.value = false
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function deleteIaCModel(id: string) {
  try {
    await api.del(`/api/v1/delivery/iac-models/${id}`)
    ElMessage.success('模板已删除')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function saveSpec() {
  try {
    await api.post('/api/v1/delivery/specs', specForm.value)
    ElMessage.success('服务资源规格已更新')
    specDlg.value = false
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function uploadCert() {
  try {
    await api.post('/api/v1/delivery/certs', certForm.value)
    ElMessage.success('X.509 证书已解析元数据并加密入库')
    certDlg.value = false
    certForm.value = { certKey: '', certPem: '' }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function resolveKitting() {
  if (!resolveRulesetId.value) return
  try {
    const { data } = await api.post<{ items: KittingResolvedItem[] }>('/api/v1/delivery/kitting/resolve', {
      rulesetId: resolveRulesetId.value,
      vars: { deploy_version: resolveVersion.value, arch: resolveArch.value },
    })
    resolvedKitting.value = data.items || []
    ElMessage.success(`已解析 ${resolvedKitting.value.length} 条安全齐套制品路径`)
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
      title="版本交付中心"
      description="统一管理 IaC 基础设施模板、K8s 服务规格与三级参数合并预览、加密证书有效期巡检、版本齐套解析及 M1/M2/M3 多模式可控交付。"
      :icon="Rocket"
      :badge="`${projects.length} 个交付单`"
      :tabs="[
        { key: 'projects', label: '版本交付流水线', count: projects.length },
        { key: 'specs', label: '规格与三级参数合并', count: specs.length },
        { key: 'iac', label: 'IaC 模板库', count: iacModels.length },
        { key: 'certs', label: '证书库与齐套', count: certs.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button v-if="activeTab === 'iac'" type="primary" @click="iacDlg = true"><Plus :size="14" /><span class="ks-gap">新建 IaC 模板</span></el-button>
        <el-button v-else-if="activeTab === 'specs'" type="primary" @click="specDlg = true"><Plus :size="14" /><span class="ks-gap">维护服务规格</span></el-button>
        <el-button v-else-if="activeTab === 'certs'" type="primary" @click="certDlg = true"><Plus :size="14" /><span class="ks-gap">导入证书</span></el-button>
        <el-button v-else type="primary" @click="projDlg = true"><Rocket :size="14" /><span class="ks-gap">新建版本交付单</span></el-button>
      </template>
    </KsBanner>

    <!-- Tab 1: Delivery Projects & Batch/M1/M2/M3 Pipeline -->
    <div v-if="activeTab === 'projects'" class="ks-split">
      <div class="ki-card">
        <div class="ki-card__title"><span>交付单列表</span></div>
        <div class="ks-list">
          <button
            v-for="p in projects"
            :key="p.delivery_id"
            type="button"
            class="ks-list-item"
            :class="{ 'is-active': activeProj?.delivery_id === p.delivery_id }"
            @click="openProject(p.delivery_id)"
          >
            <div class="ks-list-item__top">
              <span class="ks-list-item__name">{{ p.release_name }}</span>
              <span class="ki-badge" :class="statusPill(p.status)">{{ statusLabel(p.status) }}</span>
            </div>
            <div class="ks-list-item__meta">
              <span class="ki-mono">{{ p.release_version }} · {{ p.env_tier.toUpperCase() }} · {{ p.schedule_mode }}</span>
              <span>{{ p.created_by }}</span>
            </div>
          </button>
        </div>
      </div>

      <div v-if="activeProj" class="ks-stack">
        <div class="ki-card">
          <div class="ki-card__title">
            <div>
              <span>{{ activeProj.release_name }}</span>
              <span class="ki-badge ks-pill-blue ks-ml ki-mono">{{ activeProj.release_version }}</span>
              <span class="ki-badge ks-ml" :class="statusPill(activeProj.status)">{{ statusLabel(activeProj.status) }}</span>
            </div>
            <div class="ki-row-actions">
              <el-button size="small" @click="preflightProject(activeProj.delivery_id)">
                <ShieldCheck :size="12" /><span class="ks-gap-xs">交付预检</span>
              </el-button>
              <el-button
                v-if="['CREATED', 'PREPARING'].includes(activeProj.status)"
                size="small"
                type="primary"
                @click="startProject(activeProj)"
              >
                <Play :size="12" /><span class="ks-gap-xs">启动交付</span>
              </el-button>
              <el-button
                v-if="activeProj.status === 'PAUSED'"
                size="small"
                type="primary"
                @click="resumeProject(activeProj.delivery_id)"
              >
                <Play :size="12" /><span class="ks-gap-xs">批准放行继续</span>
              </el-button>
              <el-button
                v-if="['DEPLOYING', 'PAUSED'].includes(activeProj.status)"
                size="small"
                type="danger"
                plain
                @click="cancelProject(activeProj.delivery_id)"
              >
                <Square :size="12" /><span class="ks-gap-xs">中止</span>
              </el-button>
            </div>
          </div>

          <div class="ks-meta-strip">
            <span>目标环境：<strong class="ki-mono">{{ activeProj.env_tier }}</strong></span>
            <span>编排策略：<strong class="ki-mono">{{ activeProj.schedule_mode }}</strong></span>
            <span>变更工单：<strong class="ki-mono">{{ activeProj.orc_ticket_no || '无需工单' }}</strong></span>
          </div>

          <div v-if="activeProj.preflight" class="ks-preflight-box" :class="activeProj.preflight.passed ? 'is-ok' : 'is-warn'">
            <CheckCircle2 :size="15" />
            <span v-if="activeProj.preflight.passed">最近一次预检通过，环境参数、规格与证书均满足交付条件。</span>
            <span v-else>预检提示：{{ (activeProj.preflight.issues || []).join('；') }}</span>
          </div>

          <el-table :data="activeProj.tasks || []" size="small">
            <el-table-column prop="batch_no" label="批次" width="70">
              <template #default="{ row }"><span class="ki-badge ks-pill-neutral">#{{ row.batch_no }}</span></template>
            </el-table-column>
            <el-table-column prop="service_name" label="服务名称" min-width="150">
              <template #default="{ row }">
                <span class="ks-cell-main">{{ row.service_name }}</span>
                <span v-if="row.pause_after" class="ki-badge ks-pill-warn ks-ml">批后审批暂停</span>
              </template>
            </el-table-column>
            <el-table-column label="当前阶段" width="120">
              <template #default="{ row }"><span class="ki-badge ks-pill-blue">{{ stageLabel(row.stage) }}</span></template>
            </el-table-column>
            <el-table-column label="执行状态" width="120">
              <template #default="{ row }"><span class="ki-badge" :class="statusPill(row.status)">{{ statusLabel(row.status) }}</span></template>
            </el-table-column>
            <el-table-column label="拨测地址 / 错误信息" min-width="180">
              <template #default="{ row }">
                <span v-if="row.error_message" class="ks-err-text">{{ row.error_message }}</span>
                <span v-else class="ki-mono ki-muted">{{ row.dialing_url || '自动健康校验' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="100">
              <template #default="{ row }">
                <el-button v-if="row.status === 'FAILED'" size="small" @click="retryTask(activeProj.delivery_id, row.task_id)">
                  <RotateCw :size="12" /><span class="ks-gap-xs">重试</span>
                </el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </div>
      <div v-else class="ki-card ks-empty-box">
        <p class="ki-muted">暂无版本交付单，请点击右上角「新建版本交付单」发起分批/M1/M2/M3 可控交付。</p>
      </div>
    </div>

    <!-- Tab 2: K8s Specs & Authoritative 3-Level Merge Previewer -->
    <div v-else-if="activeTab === 'specs'" class="ks-stack">
      <div class="ki-card">
        <div class="ki-card__title">
          <span><Layers :size="15" class="ks-inline-icon" /> K8s 服务资源规格矩阵</span>
          <el-button size="small" type="primary" @click="specDlg = true"><Plus :size="12" /><span class="ks-gap-xs">新增/更新规格</span></el-button>
        </div>
        <el-table :data="specs" size="small" empty-text="暂无服务资源规格">
          <el-table-column prop="service_name" label="服务名" min-width="150" />
          <el-table-column prop="param_prefix" label="参数前缀" width="120">
            <template #default="{ row }"><span class="ki-mono">spec@{{ row.param_prefix }}*</span></template>
          </el-table-column>
          <el-table-column label="CPU (申请 / 上限)" width="170">
            <template #default="{ row }"><span class="ki-mono">{{ row.cpu_apply_milli }}m / {{ row.cpu_limit_milli }}m</span></template>
          </el-table-column>
          <el-table-column label="内存 (申请 / 上限)" width="170">
            <template #default="{ row }"><span class="ki-mono">{{ row.mem_apply_mi }}Mi / {{ row.mem_limit_mi }}Mi</span></template>
          </el-table-column>
          <el-table-column prop="replicas" label="副本数" width="80" />
        </el-table>
      </div>

      <div class="ki-card">
        <div class="ki-card__title">
          <span><SlidersHorizontal :size="15" class="ks-inline-icon" /> 三级生效参数合并预览（规格 &gt; 服务级 &gt; 全局级）</span>
          <div class="ks-merge-controls">
            <el-select v-model="mergeEnv" size="small" style="width: 100px" @change="loadMergedParams">
              <el-option v-for="e in ['dev', 'sit', 'uat', 'beta', 'prod']" :key="e" :label="e.toUpperCase()" :value="e" />
            </el-select>
            <el-input v-model="mergeService" size="small" placeholder="服务名" style="width: 180px" @keyup.enter="loadMergedParams" />
            <el-button size="small" type="primary" @click="loadMergedParams">实时演算</el-button>
          </div>
        </div>
        <el-table :data="mergedParams" size="small" empty-text="当前条件下无生效参数">
          <el-table-column prop="key" label="参数键" min-width="200"><template #default="{ row }"><span class="ki-mono">{{ row.key }}</span></template></el-table-column>
          <el-table-column prop="value" label="最终生效值" min-width="200"><template #default="{ row }"><span class="ki-mono">{{ row.value }}</span></template></el-table-column>
          <el-table-column label="生效层级" width="120">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.source === 'SPEC' ? 'ks-pill-ok' : row.source === 'SERVICE' ? 'ks-pill-blue' : 'ks-pill-neutral'">
                {{ row.source === 'SPEC' ? '规格派生' : row.source === 'SERVICE' ? '服务覆盖' : '全局基线' }}
              </span>
            </template>
          </el-table-column>
          <el-table-column label="覆写标记" width="100">
            <template #default="{ row }">
              <span v-if="row.overridden" class="ki-badge ks-pill-warn">已覆写下层</span>
              <span v-else class="ki-muted">直接继承</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <!-- Tab 3: IaC Models -->
    <div v-else-if="activeTab === 'iac'" class="ki-card">
      <div class="ki-card__title">
        <span><FileCode2 :size="15" class="ks-inline-icon" /> IaC 基础设施与部署编排模板</span>
      </div>
      <el-table :data="iacModels" size="small" empty-text="暂无 IaC 模板">
        <el-table-column prop="model_name" label="模板名称" min-width="180" />
        <el-table-column prop="source_kind" label="引擎类型" width="120">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.source_kind }}</span></template>
        </el-table-column>
        <el-table-column prop="latest_version" label="最新版本" width="110">
          <template #default="{ row }"><span class="ki-badge ks-pill-ok ki-mono">{{ row.latest_version }}</span></template>
        </el-table-column>
        <el-table-column prop="description" label="用途说明" min-width="200" />
        <el-table-column label="操作" width="90">
          <template #default="{ row }">
            <el-button size="small" type="danger" plain @click="deleteIaCModel(row.iac_model_id)"><Trash2 :size="12" /></el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 4: Encrypted Cert Vault & Kitting Path Resolver -->
    <div v-else class="ks-stack">
      <div class="ki-card">
        <div class="ki-card__title">
          <span>加密 X.509 证书库与到期预警（180 天黄灯 / 30 天红灯）</span>
          <el-button size="small" type="primary" @click="certDlg = true"><Plus :size="12" /><span class="ks-gap-xs">导入 PEM 证书</span></el-button>
        </div>
        <el-table :data="certs" size="small" empty-text="暂无证书资产">
          <el-table-column prop="cert_key" label="证书标识" width="170"><template #default="{ row }"><span class="ki-mono">{{ row.cert_key }}</span></template></el-table-column>
          <el-table-column prop="subject_cn" label="证书主题 (CN)" min-width="180" />
          <el-table-column prop="issuer_cn" label="签发机构" min-width="150" />
          <el-table-column label="到期日期" width="120"><template #default="{ row }">{{ fmtDate(row.expires_at) }}</template></el-table-column>
          <el-table-column label="剩余天数与告警" width="150">
            <template #default="{ row }">
              <span class="ki-badge" :class="statusPill(row.alert_level)">
                {{ row.days_remaining }} 天 ({{ row.alert_level }})
              </span>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div class="ki-card">
        <div class="ki-card__title">
          <span>版本齐套路径安全解析</span>
          <div class="ks-merge-controls">
            <el-select v-model="resolveRulesetId" size="small" style="width: 200px" placeholder="选择齐套规则集">
              <el-option v-for="r in rulesets" :key="r.ruleset_id" :label="r.ruleset_name" :value="r.ruleset_id" />
            </el-select>
            <el-input v-model="resolveVersion" size="small" placeholder="版本号" style="width: 110px" />
            <el-select v-model="resolveArch" size="small" style="width: 100px">
              <el-option label="amd64" value="amd64" />
              <el-option label="arm64" value="arm64" />
            </el-select>
            <el-button size="small" type="primary" @click="resolveKitting">解析清单</el-button>
          </div>
        </div>
        <el-table :data="resolvedKitting" size="small" empty-text="点击右上角「解析清单」校验当前版本各制品齐套状态">
          <el-table-column prop="rule_name" label="规则名" width="160" />
          <el-table-column prop="rendered_path" label="解析后安全路径" min-width="240"><template #default="{ row }"><span class="ki-mono">{{ row.rendered_path }}</span></template></el-table-column>
          <el-table-column prop="target_type" label="制品类型" width="110" />
          <el-table-column label="齐套验签" width="120">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.verified ? 'ks-pill-ok' : 'ks-pill-warn'">
                {{ row.verified ? '已匹配且验签' : '待上传/验签' }}
              </span>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <!-- Create Delivery Project Modal -->
    <el-dialog v-model="projDlg" title="新建版本交付单" width="580px">
      <el-form label-position="top">
        <div class="ks-grid-2">
          <el-form-item label="交付单名称" required><el-input v-model="projForm.releaseName" /></el-form-item>
          <el-form-item label="目标版本号" required><el-input v-model="projForm.releaseVersion" /></el-form-item>
          <el-form-item label="目标环境" required>
            <el-select v-model="projForm.envTier" style="width: 100%">
              <el-option v-for="e in ['dev', 'sit', 'uat', 'beta', 'prod']" :key="e" :label="e.toUpperCase()" :value="e" />
            </el-select>
          </el-form-item>
          <el-form-item label="调度模式" required>
            <el-select v-model="projForm.scheduleMode" style="width: 100%">
              <el-option label="BATCH (按批并发推进)" value="BATCH" />
              <el-option label="M1 (仅顺序部署)" value="M1" />
              <el-option label="M2 (部署+启动检查+拨测)" value="M2" />
              <el-option label="M3 (全量严格拨测验收)" value="M3" />
            </el-select>
          </el-form-item>
        </div>
        <el-form-item label="关联变更工单号（生产环境必填）">
          <el-input v-model="projForm.orcTicketNo" placeholder="例如: ORC-2026-0001" />
        </el-form-item>
        <div class="ks-subhead">
          <span>交付服务清单</span>
          <el-button size="small" @click="projForm.services.push({ serviceName: 'his-new-svc', batchNo: projForm.services.length + 1, pauseAfter: false, dialingUrl: '' })">
            <Plus :size="12" /> 添加服务
          </el-button>
        </div>
        <div v-for="(s, idx) in projForm.services" :key="idx" class="ks-svc-edit-row">
          <el-input v-model="s.serviceName" size="small" placeholder="服务名" style="flex: 1" />
          <el-input-number v-model="s.batchNo" size="small" :min="1" :max="20" style="width: 90px" />
          <el-checkbox v-model="s.pauseAfter">批后暂停</el-checkbox>
          <el-button size="small" type="danger" plain :disabled="projForm.services.length <= 1" @click="projForm.services.splice(idx, 1)">
            <Trash2 :size="12" />
          </el-button>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="projDlg = false">取消</el-button>
        <el-button type="primary" @click="createDeliveryProject">创建交付单</el-button>
      </template>
    </el-dialog>

    <!-- Create IaC Model Modal -->
    <el-dialog v-model="iacDlg" title="保存 IaC 编排模板" width="560px">
      <el-form label-position="top">
        <div class="ks-grid-2">
          <el-form-item label="模板名称" required><el-input v-model="iacForm.modelName" placeholder="例如: his-emr-k8s-deploy" /></el-form-item>
          <el-form-item label="模板类型">
            <el-select v-model="iacForm.sourceKind" style="width: 100%">
              <el-option label="IaC ROS / K8s YAML" value="iac_ros" />
              <el-option label="Terraform HCL/JSON" value="terraform" />
              <el-option label="AppDeploy 模板" value="appdeploy" />
            </el-select>
          </el-form-item>
        </div>
        <el-form-item label="说明"><el-input v-model="iacForm.description" /></el-form-item>
        <el-form-item label="模板内容 (YAML / JSON)" required>
          <el-input v-model="iacForm.templateBody" type="textarea" :rows="7" class="ki-mono" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="iacDlg = false">取消</el-button>
        <el-button type="primary" @click="saveIaCModel">校验并保存</el-button>
      </template>
    </el-dialog>

    <!-- Upsert K8s Spec Modal -->
    <el-dialog v-model="specDlg" title="维护 K8s 服务资源规格" width="520px">
      <el-form label-position="top">
        <div class="ks-grid-2">
          <el-form-item label="服务名" required><el-input v-model="specForm.serviceName" /></el-form-item>
          <el-form-item label="参数前缀" required><el-input v-model="specForm.paramPrefix" /></el-form-item>
          <el-form-item label="CPU 申请" required><el-input v-model="specForm.cpuApply" placeholder="500m" /></el-form-item>
          <el-form-item label="CPU 上限" required><el-input v-model="specForm.cpuLimit" placeholder="2" /></el-form-item>
          <el-form-item label="内存申请" required><el-input v-model="specForm.memApply" placeholder="512Mi" /></el-form-item>
          <el-form-item label="内存上限" required><el-input v-model="specForm.memLimit" placeholder="2Gi" /></el-form-item>
        </div>
        <el-form-item label="目标副本数"><el-input-number v-model="specForm.replicas" :min="1" :max="100" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="specDlg = false">取消</el-button>
        <el-button type="primary" @click="saveSpec">保存规格</el-button>
      </template>
    </el-dialog>

    <!-- Upload X.509 Cert Modal -->
    <el-dialog v-model="certDlg" title="导入并加密保存 X.509 证书" width="540px">
      <el-form label-position="top">
        <el-form-item label="证书标识键" required><el-input v-model="certForm.certKey" placeholder="例如: his-ingress-tls" /></el-form-item>
        <el-form-item label="PEM 证书内容（将自动解析主题、签发方与到期日）" required>
          <el-input v-model="certForm.certPem" type="textarea" :rows="7" placeholder="-----BEGIN CERTIFICATE-----" class="ki-mono" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="certDlg = false">取消</el-button>
        <el-button type="primary" @click="uploadCert">解析并加密入库</el-button>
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

.ks-meta-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 20px;
  padding: 10px 14px;
  border-radius: var(--ki-radius-md);
  background-color: var(--ki-bg-subtle);
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-secondary);
  margin-bottom: var(--ki-space-3);
}

.ks-preflight-box {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  border-radius: var(--ki-radius-md);
  font-size: var(--ki-fs-xs);
  margin-bottom: var(--ki-space-3);
}

.ks-preflight-box.is-ok {
  background-color: var(--ki-status-ok-subtle);
  border: 1px solid var(--ki-status-ok-border);
  color: var(--ki-status-ok-text);
}

.ks-preflight-box.is-warn {
  background-color: var(--ki-status-warn-subtle);
  border: 1px solid var(--ki-status-warn-border);
  color: var(--ki-status-warn-text);
}

.ks-merge-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.ks-grid-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.ks-subhead {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--ki-fs-sm);
  font-weight: var(--ki-fw-semibold);
  margin-bottom: 8px;
}

.ks-svc-edit-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.ks-cell-main {
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
}

.ks-err-text {
  color: var(--ki-status-danger-text);
  font-size: var(--ki-fs-xs);
  overflow-wrap: anywhere;
}

.ks-empty-box {
  padding: 40px 24px;
  text-align: center;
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
