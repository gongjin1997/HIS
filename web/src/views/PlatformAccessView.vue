<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, Plus, RefreshCw, ShieldCheck, Trash2, Unlock, X } from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api, ApiError } from '@/api/client'

interface UserRow {
  user_id: string
  username: string
  display_name: string
  email: string
  status: string
  failed_attempts: number
  roles: string[]
}

interface RoleRow {
  role_id: string
  code: string
  name: string
  scope_level: string
  description: string
  permissions: string[]
}

interface PolicyRow {
  policy_id: string
  method: string
  path_pattern: string
  required_perm: string
  scope_level: string
  enabled: boolean
  description: string
}

interface ORCTicketRow {
  ticket_id: string
  ticket_no: string
  title: string
  target_env: string
  risk_level: string
  status: string
  valid_from: string
  valid_until: string
  requester: string
  approver?: string
}

interface DictionaryRow {
  dict_id: string
  dict_group: string
  dict_key: string
  dict_value: string
  description: string
}

const activeTab = ref('users')
const loading = ref(false)
const keyword = ref('')
const users = ref<UserRow[]>([])
const roles = ref<RoleRow[]>([])
const policies = ref<PolicyRow[]>([])
const tickets = ref<ORCTicketRow[]>([])
const dicts = ref<DictionaryRow[]>([])

const userDlg = ref(false)
const userForm = ref({ username: '', displayName: '', email: '', password: '', roleId: 'role-workspace-op' })

const orcDlg = ref(false)
const orcForm = ref({ ticketNo: '', title: '', targetEnv: 'prod', riskLevel: 'HIGH', windowHours: 24 })

const dictDlg = ref(false)
const dictForm = ref({ dictGroup: 'env_tier', dictKey: '', dictValue: '', description: '' })

const filteredUsers = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  if (!q) return users.value
  return users.value.filter(
    (u) => u.username.toLowerCase().includes(q) || u.display_name.toLowerCase().includes(q) || u.email.toLowerCase().includes(q)
  )
})

function scopeLabel(lv: string) {
  return lv === 'PLATFORM' ? '平台级' : lv === 'WORKSPACE' ? '企业空间级' : '项目级'
}

function fmtTime(iso: string) {
  if (!iso) return '-'
  return new Date(iso).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    const [u, r, p, o, d] = await Promise.all([
      api.get<{ items: UserRow[] }>('/api/v1/iam/users'),
      api.get<{ items: RoleRow[] }>('/api/v1/iam/roles'),
      api.get<{ items: PolicyRow[] }>('/api/v1/iam/route-policies'),
      api.get<{ items: ORCTicketRow[] }>('/api/v1/iam/orc/tickets'),
      api.get<{ items: DictionaryRow[] }>('/api/v1/iam/dictionaries'),
    ])
    users.value = u.data.items || []
    roles.value = r.data.items || []
    policies.value = p.data.items || []
    tickets.value = o.data.items || []
    dicts.value = d.data.items || []
  } finally {
    loading.value = false
  }
}

async function createUser() {
  try {
    await api.post('/api/v1/iam/users', userForm.value)
    ElMessage.success('账号创建成功')
    userDlg.value = false
    userForm.value = { username: '', displayName: '', email: '', password: '', roleId: 'role-workspace-op' }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function unlockUser(u: UserRow) {
  try {
    await api.post(`/api/v1/iam/users/${u.user_id}/unlock`)
    ElMessage.success(`账号 ${u.username} 已解锁并清空失败计数`)
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function createORCTicket() {
  try {
    await api.post('/api/v1/iam/orc/tickets', orcForm.value)
    ElMessage.success('变更风控工单已提交审批')
    orcDlg.value = false
    orcForm.value = { ticketNo: '', title: '', targetEnv: 'prod', riskLevel: 'HIGH', windowHours: 24 }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function decideORC(ticketId: string, approve: boolean) {
  try {
    await api.post(`/api/v1/iam/orc/tickets/${ticketId}/decide`, { approve, rejectReason: approve ? '' : '变更窗口评估未通过' })
    ElMessage.success(approve ? '变更工单已批准放行' : '变更工单已驳回')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function upsertDict() {
  try {
    await api.post('/api/v1/iam/dictionaries', dictForm.value)
    ElMessage.success('数据字典项已保存')
    dictDlg.value = false
    dictForm.value = { dictGroup: 'env_tier', dictKey: '', dictValue: '', description: '' }
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

async function deleteDict(id: string) {
  try {
    await api.del(`/api/v1/iam/dictionaries/${id}`)
    ElMessage.success('字典项已删除')
    await load()
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : String(e))
  }
}

onMounted(load)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      title="访问控制与风控治理"
      description="集中管理平台成员账号、角色权限模板、接口鉴权策略、生产变更风控工单（ORC）与系统级数据字典。"
      :icon="ShieldCheck"
      :tabs="[
        { key: 'users', label: '用户账号', count: users.length },
        { key: 'roles', label: '角色权限', count: roles.length },
        { key: 'orc', label: '变更风控工单', count: tickets.length },
        { key: 'dicts', label: '系统数据字典', count: dicts.length },
        { key: 'policies', label: '接口鉴权规则', count: policies.length },
      ]"
      :active-tab="activeTab"
      @update:active-tab="activeTab = $event"
    >
      <template #actions>
        <el-button :loading="loading" @click="load"><RefreshCw :size="14" /><span class="ks-gap">刷新</span></el-button>
        <el-button v-if="activeTab === 'orc'" type="primary" @click="orcDlg = true"><Plus :size="14" /><span class="ks-gap">申请变更工单</span></el-button>
        <el-button v-else-if="activeTab === 'dicts'" type="primary" @click="dictDlg = true"><Plus :size="14" /><span class="ks-gap">新增字典项</span></el-button>
        <el-button v-else type="primary" @click="userDlg = true"><Plus :size="14" /><span class="ks-gap">创建用户</span></el-button>
      </template>
    </KsBanner>

    <div v-if="activeTab === 'users'" class="ki-card">
      <div class="ks-bar">
        <el-input v-model="keyword" placeholder="按用户名、姓名或邮箱搜索..." clearable style="max-width: 300px" />
      </div>
      <el-table :data="filteredUsers" size="small">
        <el-table-column label="用户" min-width="180">
          <template #default="{ row }">
            <div class="ks-cell-main">{{ row.display_name }}</div>
            <div class="ks-cell-sub ki-mono">{{ row.username }}</div>
          </template>
        </el-table-column>
        <el-table-column prop="email" label="联系邮箱" min-width="190" />
        <el-table-column label="绑定角色" min-width="180">
          <template #default="{ row }">
            <span v-for="rc in row.roles || []" :key="rc" class="ki-badge ks-pill-blue ks-mr">{{ rc }}</span>
          </template>
        </el-table-column>
        <el-table-column label="登录状态" width="130">
          <template #default="{ row }">
            <span class="ki-badge" :class="row.status === 'ACTIVE' ? 'ks-pill-ok' : 'ks-pill-danger'">
              {{ row.status === 'ACTIVE' ? '正常' : row.status }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120">
          <template #default="{ row }">
            <el-button v-if="row.failed_attempts > 0 || row.status !== 'ACTIVE'" size="small" @click="unlockUser(row)">
              <Unlock :size="12" /><span class="ks-gap-xs">解锁</span>
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else-if="activeTab === 'roles'" class="ki-card">
      <el-table :data="roles" size="small">
        <el-table-column label="角色名称" width="200">
          <template #default="{ row }">
            <div class="ks-cell-main">{{ row.name }}</div>
            <div class="ks-cell-sub ki-mono">{{ row.code }}</div>
          </template>
        </el-table-column>
        <el-table-column label="管理层级" width="120">
          <template #default="{ row }">{{ scopeLabel(row.scope_level) }}</template>
        </el-table-column>
        <el-table-column prop="description" label="职责说明" min-width="220" />
        <el-table-column label="权限项数" width="120">
          <template #default="{ row }">
            <span class="ki-badge ks-pill-neutral">
              {{ row.permissions?.includes('*') ? '全部权限' : `${row.permissions?.length || 0} 项权限` }}
            </span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else-if="activeTab === 'orc'" class="ki-card">
      <el-table :data="tickets" size="small" empty-text="暂无变更风控工单">
        <el-table-column prop="ticket_no" label="工单编号" width="160"><template #default="{ row }"><span class="ki-mono ks-cell-main">{{ row.ticket_no }}</span></template></el-table-column>
        <el-table-column prop="title" label="变更事项" min-width="200" />
        <el-table-column label="环境 / 风险" width="140">
          <template #default="{ row }">
            <span class="ki-badge ks-pill-blue ki-mono ks-mr">{{ row.target_env }}</span>
            <span class="ki-badge" :class="row.risk_level === 'HIGH' ? 'ks-pill-danger' : 'ks-pill-warn'">{{ row.risk_level }}</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            <span class="ki-badge" :class="row.status === 'APPROVED' ? 'ks-pill-ok' : row.status === 'REJECTED' ? 'ks-pill-danger' : 'ks-pill-warn'">
              {{ row.status === 'APPROVED' ? '已批准' : row.status === 'REJECTED' ? '已驳回' : '待审批' }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="变更窗口截止" width="155"><template #default="{ row }"><span class="ki-muted">{{ fmtTime(row.valid_until) }}</span></template></el-table-column>
        <el-table-column label="审批操作" width="170">
          <template #default="{ row }">
            <div v-if="row.status === 'PENDING'" class="ki-row-actions">
              <el-button size="small" type="primary" @click="decideORC(row.ticket_id, true)"><Check :size="12" /> 批准</el-button>
              <el-button size="small" type="danger" plain @click="decideORC(row.ticket_id, false)"><X :size="12" /> 驳回</el-button>
            </div>
            <span v-else class="ki-muted">{{ row.approver || '-' }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else-if="activeTab === 'dicts'" class="ki-card">
      <el-table :data="dicts" size="small" empty-text="暂无系统字典项">
        <el-table-column prop="dict_group" label="字典分组" width="160"><template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.dict_group }}</span></template></el-table-column>
        <el-table-column prop="dict_key" label="键名" width="160"><template #default="{ row }"><span class="ki-mono">{{ row.dict_key }}</span></template></el-table-column>
        <el-table-column prop="dict_value" label="显示值" min-width="180" />
        <el-table-column prop="description" label="说明" min-width="200" />
        <el-table-column label="操作" width="80">
          <template #default="{ row }">
            <el-button size="small" type="danger" plain @click="deleteDict(row.dict_id)"><Trash2 :size="12" /></el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else class="ki-card">
      <el-table :data="policies" size="small">
        <el-table-column prop="method" label="方法" width="90">
          <template #default="{ row }"><span class="ki-badge ks-pill-blue ki-mono">{{ row.method }}</span></template>
        </el-table-column>
        <el-table-column prop="path_pattern" label="受控接口路径" min-width="230">
          <template #default="{ row }"><span class="ki-mono">{{ row.path_pattern }}</span></template>
        </el-table-column>
        <el-table-column prop="required_perm" label="所需权限标识" width="200">
          <template #default="{ row }"><span class="ki-mono">{{ row.required_perm }}</span></template>
        </el-table-column>
        <el-table-column label="作用域" width="110">
          <template #default="{ row }">{{ scopeLabel(row.scope_level) }}</template>
        </el-table-column>
        <el-table-column prop="description" label="策略说明" min-width="180" />
      </el-table>
    </div>

    <!-- Create User Modal -->
    <el-dialog v-model="userDlg" title="创建平台用户" width="460px">
      <el-form label-position="top">
        <el-form-item label="登录用户名" required><el-input v-model="userForm.username" placeholder="例如: deploy-ops" /></el-form-item>
        <el-form-item label="姓名"><el-input v-model="userForm.displayName" placeholder="例如: 张工" /></el-form-item>
        <el-form-item label="邮箱"><el-input v-model="userForm.email" placeholder="ops@hospital.local" /></el-form-item>
        <el-form-item label="初始密码（8-32位，需包含大小写字母、数字和特殊符号）" required>
          <el-input v-model="userForm.password" type="password" show-password placeholder="例如: OpsPass#2026!" />
        </el-form-item>
        <el-form-item label="分配角色">
          <el-select v-model="userForm.roleId" style="width: 100%">
            <el-option v-for="r in roles" :key="r.role_id" :label="`${r.name} (${r.code})`" :value="r.role_id" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="userDlg = false">取消</el-button>
        <el-button type="primary" @click="createUser">确认创建</el-button>
      </template>
    </el-dialog>

    <!-- Create ORC Ticket Modal -->
    <el-dialog v-model="orcDlg" title="提交生产变更风控工单" width="480px">
      <el-form label-position="top">
        <el-form-item label="工单编号" required><el-input v-model="orcForm.ticketNo" placeholder="例如: ORC-2026-0108" /></el-form-item>
        <el-form-item label="变更事项标题" required><el-input v-model="orcForm.title" placeholder="例如: HIS 门急诊核心服务季度升级" /></el-form-item>
        <el-form-item label="目标环境">
          <el-select v-model="orcForm.targetEnv" style="width: 100%">
            <el-option v-for="e in ['prod', 'beta', 'uat', 'sit', 'dev']" :key="e" :label="e.toUpperCase()" :value="e" />
          </el-select>
        </el-form-item>
        <el-form-item label="风险等级">
          <el-select v-model="orcForm.riskLevel" style="width: 100%">
            <el-option label="高风险 (HIGH)" value="HIGH" />
            <el-option label="中风险 (MEDIUM)" value="MEDIUM" />
            <el-option label="低风险 (LOW)" value="LOW" />
          </el-select>
        </el-form-item>
        <el-form-item label="变更窗口时长（小时）"><el-input-number v-model="orcForm.windowHours" :min="1" :max="168" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="orcDlg = false">取消</el-button>
        <el-button type="primary" @click="createORCTicket">提交审批</el-button>
      </template>
    </el-dialog>

    <!-- Create Dict Modal -->
    <el-dialog v-model="dictDlg" title="维护系统数据字典项" width="460px">
      <el-form label-position="top">
        <el-form-item label="字典分组" required><el-input v-model="dictForm.dictGroup" placeholder="例如: security_zone" /></el-form-item>
        <el-form-item label="字典键" required><el-input v-model="dictForm.dictKey" placeholder="例如: dmz-core" /></el-form-item>
        <el-form-item label="字典值" required><el-input v-model="dictForm.dictValue" placeholder="例如: 核心隔离区" /></el-form-item>
        <el-form-item label="说明"><el-input v-model="dictForm.description" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dictDlg = false">取消</el-button>
        <el-button type="primary" @click="upsertDict">保存</el-button>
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
  margin-right: 4px;
}

.ks-bar {
  margin-bottom: var(--ki-space-3);
}

.ks-cell-main {
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-text-primary);
}

.ks-cell-sub {
  font-size: var(--ki-fs-xs);
  color: var(--ki-text-muted);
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
