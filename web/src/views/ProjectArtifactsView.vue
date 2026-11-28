<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  CheckCircle2,
  Container,
  Download,
  Package,
  Plus,
  RefreshCw,
  ShieldCheck,
  Tag,
  Trash2,
  Upload,
} from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError, apiRequest } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

interface ArtifactFile {
  file_id: string
  filename: string
  content_type: string
  size_bytes: number
  sha256: string
  ed25519_sig?: string
  cms_verified: boolean
  verification_status: string
  dedup_saved_bytes: number
  created_by: string
  created_at: string
}

interface ArtifactRelease {
  release_id: string
  name: string
  version: string
  file_id: string
  channel: string
  created_by: string
  created_at: string
}

interface OCIRegistry {
  registry_id: string
  name: string
  registry_url: string
  username: string
  insecure_tls: boolean
  created_by: string
  created_at: string
}

interface OCIPushJob {
  oci_job_id: string
  file_id: string
  source_sha256: string
  registry_id: string
  target_image: string
  expected_arch: string
  detected_arch: string
  detected_os: string
  manifest_digest: string
  layer_count: number
  dry_run: boolean
  status: string
  error_message?: string
  created_by: string
  created_at: string
}

const scope = useScopeStore()
const activeTab = ref('files')
const loading = ref(false)
const uploading = ref(false)
const files = ref<ArtifactFile[]>([])
const releases = ref<ArtifactRelease[]>([])
const registries = ref<OCIRegistry[]>([])
const ociJobs = ref<OCIPushJob[]>([])

// Promote release dialog
const releaseDlg = ref(false)
const releaseForm = ref({ name: '', version: 'v1.0.0', fileId: '', channel: 'stable' })

// OCI Registry dialog
const regDlg = ref(false)
const regForm = ref({ name: '', registryUrl: 'registry.hospital.local:5000', username: '', password: '', insecureTls: false })

// OCI Push dialog
const pushDlg = ref(false)
const pushForm = ref({ fileId: '', registryId: '', targetImage: 'his-core/emr:v1.0.0', expectedArch: 'amd64', dryRun: true })

const totalSizeBytes = computed(() => files.value.reduce((acc, f) => acc + (f.size_bytes || 0), 0))
const totalDedupSaved = computed(() => files.value.reduce((acc, f) => acc + (f.dedup_saved_bytes || 0), 0))
const verifiedCount = computed(() => files.value.filter((f) => f.verification_status === 'VERIFIED').length)

function fmtBytes(n: number) {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

function fmtTime(iso: string) {
  if (!iso) return '-'
  return new Date(iso).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const [fRes, rRes, regRes, jRes] = await Promise.all([
      api.get<{ items: ArtifactFile[] }>('/api/v1/foundation/artifacts/detailed'),
      api.get<{ items: ArtifactRelease[] }>('/api/v1/foundation/artifacts/releases'),
      api.get<{ items: OCIRegistry[] }>('/api/v1/foundation/oci/registries'),
      api.get<{ items: OCIPushJob[] }>('/api/v1/foundation/oci/jobs'),
    ])
    files.value = fRes.data.items || []
    releases.value = rRes.data.items || []
    registries.value = regRes.data.items || []
    ociJobs.value = jRes.data.items || []
    if (!pushForm.value.registryId && registries.value.length > 0) {
      pushForm.value.registryId = registries.value[0].registry_id
    }
    if (!pushForm.value.fileId && files.value.length > 0) {
      const vf = files.value.find((f) => f.verification_status === 'VERIFIED') || files.value[0]
      pushForm.value.fileId = vf.file_id
    }
  } finally {
    loading.value = false
  }
}

async function onUploadFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  uploading.value = true
  const fd = new FormData()
  fd.append('file', file)
  try {
    const { data } = await apiRequest<ArtifactFile>('POST', '/api/v1/foundation/artifacts/upload', { rawBody: fd })
    ElMessage.success(
      data.dedup_saved_bytes > 0
        ? `制品「${data.filename}」秒传去重完成，已签发数字签名`
        : `制品「${data.filename}」上传成功，已计算 SHA-256 并签发数字签名`
    )
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  } finally {
    uploading.value = false
    input.value = ''
  }
}

async function verifyStrict(row: ArtifactFile) {
  try {
    await api.post(`/api/v1/foundation/artifacts/${row.file_id}/verify-strict`, { expectedSha256: row.sha256 })
    ElMessage.success(`制品「${row.filename}」物理哈希与数字签名校验通过`)
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
    await load()
  }
}

async function downloadFile(row: ArtifactFile) {
  const res = await fetch(`/api/v1/foundation/artifacts/${encodeURIComponent(row.file_id)}/download`, {
    headers: {
      Authorization: `Bearer ${scope.token}`,
      'X-Tenant-Id': scope.tenantId,
      'X-App-Id': scope.appId,
    },
  })
  if (!res.ok) {
    ElMessage.error('下载失败，物理存储对象可能尚未上传')
    return
  }
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = row.filename
  a.click()
  URL.revokeObjectURL(url)
}

async function deleteFile(row: ArtifactFile) {
  try {
    await ElMessageBox.confirm(`确认删除制品「${row.filename}」？如已被正式版本引用将被保护拦截。`, '删除确认', { type: 'warning' })
    await api.del(`/api/v1/artifacts/files/${row.file_id}`)
    ElMessage.success('制品已删除')
    await load()
  } catch (e) {
    if (e !== 'cancel') ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

function openReleaseModal(file?: ArtifactFile) {
  releaseForm.value = {
    name: file ? file.filename.replace(/\.(tar\.gz|tgz|tar|zip|jar|bin)$/i, '') : '',
    version: 'v1.0.0',
    fileId: file?.file_id || files.value.find((f) => f.verification_status === 'VERIFIED')?.file_id || '',
    channel: 'stable',
  }
  releaseDlg.value = true
}

async function promoteRelease() {
  try {
    await api.post('/api/v1/artifacts/releases', releaseForm.value)
    ElMessage.success('正式软件版本已发布归档')
    releaseDlg.value = false
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function createRegistry() {
  try {
    await api.post('/api/v1/foundation/oci/registries', regForm.value)
    ElMessage.success('镜像仓库登记成功，凭据已加密保存')
    regDlg.value = false
    regForm.value = { name: '', registryUrl: 'registry.hospital.local:5000', username: '', password: '', insecureTls: false }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function runOCIPush() {
  try {
    const { data } = await api.post<OCIPushJob>('/api/v1/foundation/oci/push', pushForm.value)
    ElMessage.success(data.dry_run ? `架构核验通过 (${data.detected_os}/${data.detected_arch})，预演完成` : `镜像推送成功: ${data.manifest_digest}`)
    pushDlg.value = false
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
    await load()
  }
}

onMounted(load)
watch(() => [scope.tenantId, scope.appId], load)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      title="软件制品与容器镜像"
      description="提供内容寻址存储去重、数字签名严格验签、正式版本归档，以及内置免命令行 OCI 镜像架构校验与仓库推送能力。"
      :icon="Package"
      :badge="`${verifiedCount}/${files.length} 已验签`"
      :tabs="[
        { key: 'files', label: '软件制品库', count: files.length },
        { key: 'releases', label: '正式版本归档', count: releases.length },
        { key: 'oci', label: '容器镜像推送 (OCI)', count: ociJobs.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <label class="ki-upload-btn" :class="{ 'is-busy': uploading }">
          <Upload :size="14" />
          <span>{{ uploading ? '上传并签发中...' : '上传制品包' }}</span>
          <input type="file" :disabled="uploading" @change="onUploadFile" />
        </label>
        <el-button v-if="activeTab === 'oci'" type="primary" @click="pushDlg = true">
          <Container :size="14" /><span class="ks-gap">发起镜像校验与推送</span>
        </el-button>
        <el-button v-else type="primary" @click="openReleaseModal()">
          <Tag :size="14" /><span class="ks-gap">晋级正式版本</span>
        </el-button>
      </template>
    </KsBanner>

    <!-- Summary KPI Strip -->
    <div class="ks-kpi-row">
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">纳管制品包</div>
        <div class="ks-mini-kpi__val ki-num">{{ files.length }}</div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">总存储体积</div>
        <div class="ks-mini-kpi__val ki-num">{{ fmtBytes(totalSizeBytes) }}</div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">去重节省空间</div>
        <div class="ks-mini-kpi__val ki-num">{{ fmtBytes(totalDedupSaved) }}</div>
      </div>
      <div class="ki-card ks-mini-kpi">
        <div class="ks-mini-kpi__label">OCI 镜像仓库</div>
        <div class="ks-mini-kpi__val ki-num">{{ registries.length }}</div>
      </div>
    </div>

    <!-- Tab 1: Artifact Files -->
    <div v-if="activeTab === 'files'" class="ki-card">
      <el-table :data="files" size="small" empty-text="暂无制品文件，请点击右上角「上传制品包」">
        <el-table-column label="制品文件名" min-width="200">
          <template #default="{ row }">
            <div class="ks-cell-main">{{ row.filename }}</div>
            <div class="ks-cell-sub ki-mono">{{ row.file_id }}</div>
          </template>
        </el-table-column>
        <el-table-column label="大小" width="100">
          <template #default="{ row }"><span class="ki-mono">{{ fmtBytes(row.size_bytes) }}</span></template>
        </el-table-column>
        <el-table-column label="SHA-256 摘要" min-width="190">
          <template #default="{ row }"><span class="ki-mono ks-hash">{{ row.sha256 }}</span></template>
        </el-table-column>
        <el-table-column label="验签状态" width="125">
          <template #default="{ row }">
            <span
              class="ki-badge"
              :class="row.verification_status === 'VERIFIED' ? 'ks-pill-ok' : row.verification_status === 'FAILED' ? 'ks-pill-danger' : 'ks-pill-warn'"
            >
              <CheckCircle2 v-if="row.verification_status === 'VERIFIED'" :size="12" />
              <span>{{ row.verification_status === 'VERIFIED' ? '已验签' : row.verification_status === 'FAILED' ? '校验失败' : '待验签' }}</span>
            </span>
          </template>
        </el-table-column>
        <el-table-column label="上传时间" width="155">
          <template #default="{ row }"><span class="ki-muted">{{ fmtTime(row.created_at) }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="260">
          <template #default="{ row }">
            <div class="ki-row-actions">
              <el-button size="small" @click="verifyStrict(row)"><ShieldCheck :size="12" /><span class="ks-gap-xs">验签</span></el-button>
              <el-button size="small" @click="downloadFile(row)"><Download :size="12" /></el-button>
              <el-button size="small" :disabled="row.verification_status !== 'VERIFIED'" @click="openReleaseModal(row)">发版</el-button>
              <el-button size="small" type="danger" plain @click="deleteFile(row)"><Trash2 :size="12" /></el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 2: Releases -->
    <div v-else-if="activeTab === 'releases'" class="ki-card">
      <el-table :data="releases" size="small" empty-text="暂无正式归档版本，可将已验签制品晋级为正式版本">
        <el-table-column prop="name" label="软件名称" min-width="170" />
        <el-table-column prop="version" label="版本号" width="120">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.version }}</span></template>
        </el-table-column>
        <el-table-column prop="channel" label="发布通道" width="110">
          <template #default="{ row }"><span class="ki-badge ks-pill-ok">{{ row.channel }}</span></template>
        </el-table-column>
        <el-table-column prop="file_id" label="关联制品标识" min-width="180">
          <template #default="{ row }"><span class="ki-mono">{{ row.file_id }}</span></template>
        </el-table-column>
        <el-table-column prop="created_by" label="发布人" width="110" />
        <el-table-column label="归档时间" width="160">
          <template #default="{ row }"><span class="ki-muted">{{ fmtTime(row.created_at) }}</span></template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Tab 3: Native Go OCI Engine -->
    <div v-else class="ks-stack">
      <div class="ki-card">
        <div class="ki-card__title">
          <span>镜像仓库登记 ({{ registries.length }})</span>
          <el-button size="small" @click="regDlg = true"><Plus :size="12" /><span class="ks-gap-xs">新增镜像仓库</span></el-button>
        </div>
        <el-table :data="registries" size="small" empty-text="暂无已登记容器镜像仓库">
          <el-table-column prop="name" label="仓库名称" width="180" />
          <el-table-column prop="registry_url" label="仓库地址" min-width="240">
            <template #default="{ row }"><span class="ki-mono">{{ row.registry_url }}</span></template>
          </el-table-column>
          <el-table-column prop="username" label="认证账号" width="130" />
          <el-table-column label="传输模式" width="120">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.insecure_tls ? 'ks-pill-warn' : 'ks-pill-ok'">
                {{ row.insecure_tls ? '跳过证书校验' : '标准 TLS' }}
              </span>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div class="ki-card">
        <div class="ki-card__title">
          <span>OCI 镜像架构核验与推送记录 ({{ ociJobs.length }})</span>
          <el-button size="small" type="primary" @click="pushDlg = true">发起新推送</el-button>
        </div>
        <el-table :data="ociJobs" size="small" empty-text="暂无镜像推送记录">
          <el-table-column prop="target_image" label="目标镜像引用" min-width="200">
            <template #default="{ row }"><span class="ki-mono">{{ row.target_image }}</span></template>
          </el-table-column>
          <el-table-column label="架构校验" width="150">
            <template #default="{ row }">
              <span class="ki-mono">{{ row.detected_arch || '-' }} / 期望 {{ row.expected_arch }}</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="110">
            <template #default="{ row }">
              <span class="ki-badge" :class="row.status === 'SUCCEEDED' ? 'ks-pill-ok' : row.status === 'FAILED' ? 'ks-pill-danger' : 'ks-pill-blue'">
                {{ row.status === 'SUCCEEDED' ? '已完成' : row.status === 'FAILED' ? '已拦截/失败' : row.status }}
              </span>
            </template>
          </el-table-column>
          <el-table-column label="镜像摘要 / 详情" min-width="220">
            <template #default="{ row }">
              <span v-if="row.manifest_digest" class="ki-mono ks-hash">{{ row.manifest_digest }}</span>
              <span v-else class="ks-err-text">{{ row.error_message || '-' }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </div>

    <!-- Promote Release Modal -->
    <el-dialog v-model="releaseDlg" title="晋级为正式软件版本" width="460px">
      <el-form label-position="top">
        <el-form-item label="关联已验签制品" required>
          <el-select v-model="releaseForm.fileId" style="width: 100%">
            <el-option v-for="f in files" :key="f.file_id" :label="`${f.filename} (${f.verification_status})`" :value="f.file_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="软件名称" required><el-input v-model="releaseForm.name" placeholder="例如: his-emr-service" /></el-form-item>
        <el-form-item label="版本号" required><el-input v-model="releaseForm.version" placeholder="例如: v2.4.0" /></el-form-item>
        <el-form-item label="发布通道">
          <el-select v-model="releaseForm.channel" style="width: 100%">
            <el-option label="稳定版 (stable)" value="stable" />
            <el-option label="灰度版 (canary)" value="canary" />
            <el-option label="测试版 (beta)" value="beta" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="releaseDlg = false">取消</el-button>
        <el-button type="primary" @click="promoteRelease">确认发版</el-button>
      </template>
    </el-dialog>

    <!-- Add OCI Registry Modal -->
    <el-dialog v-model="regDlg" title="新增容器镜像仓库" width="460px">
      <el-form label-position="top">
        <el-form-item label="仓库名称" required><el-input v-model="regForm.name" placeholder="例如: 院内私有 Harbor" /></el-form-item>
        <el-form-item label="仓库地址" required><el-input v-model="regForm.registryUrl" placeholder="registry.hospital.local:5000" /></el-form-item>
        <el-form-item label="登录用户名"><el-input v-model="regForm.username" /></el-form-item>
        <el-form-item label="登录密码 / 访问令牌"><el-input v-model="regForm.password" type="password" show-password /></el-form-item>
        <el-form-item label="允许内网自签名证书"><el-switch v-model="regForm.insecureTls" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="regDlg = false">取消</el-button>
        <el-button type="primary" @click="createRegistry">保存仓库</el-button>
      </template>
    </el-dialog>

    <!-- Run OCI Push Modal -->
    <el-dialog v-model="pushDlg" title="原生 OCI 镜像架构校验与推送" width="500px">
      <el-form label-position="top">
        <el-form-item label="源镜像归档包 (.tar)" required>
          <el-select v-model="pushForm.fileId" style="width: 100%">
            <el-option v-for="f in files" :key="f.file_id" :label="`${f.filename} (${fmtBytes(f.size_bytes)})`" :value="f.file_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="目标镜像仓库" required>
          <el-select v-model="pushForm.registryId" style="width: 100%">
            <el-option v-for="r in registries" :key="r.registry_id" :label="`${r.name} (${r.registry_url})`" :value="r.registry_id" />
          </el-select>
        </el-form-item>
        <el-form-item label="目标镜像名称与标签" required>
          <el-input v-model="pushForm.targetImage" placeholder="例如: registry.local/his/emr:v2.4.0" />
        </el-form-item>
        <el-form-item label="期望 CPU 架构（不匹配将强制拦截）" required>
          <el-radio-group v-model="pushForm.expectedArch">
            <el-radio-button value="amd64">linux/amd64</el-radio-button>
            <el-radio-button value="arm64">linux/arm64</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="仅执行本地架构校验预演 (Dry-Run)">
          <el-switch v-model="pushForm.dryRun" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="pushDlg = false">取消</el-button>
        <el-button type="primary" @click="runOCIPush">开始执行</el-button>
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

.ks-cell-main {
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
}

.ks-cell-sub {
  font-size: 11px;
  color: var(--ki-text-muted);
}

.ks-hash {
  display: inline-block;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}

.ks-err-text {
  color: var(--ki-status-danger-text);
  font-size: var(--ki-fs-xs);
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
