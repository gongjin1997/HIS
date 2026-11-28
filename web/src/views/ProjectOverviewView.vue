<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Activity, ArrowRight, GitFork, KeyRound, Package, Rocket, TerminalSquare, Workflow } from 'lucide-vue-next'
import KsBanner from '@/components/ks/KsBanner.vue'
import { api } from '@/api/client'
import { useScopeStore } from '@/stores/scope'

const router = useRouter()
const scope = useScopeStore()
const stats = ref({ assets: 0, models: 0, hosts: 0, configs: 0, envs: 0, jobs: 0, artifacts: 0, deliveries: 0, scripts: 0 })

async function load() {
  const [m, i, h, c, e, j, a, d, s] = await Promise.all([
    api.get<{ total: number }>('/api/v1/assets/models'),
    api.get<{ total: number }>('/api/v1/assets/instances'),
    api.get<{ total: number }>('/api/v1/assets/hosts'),
    api.get<{ total: number }>('/api/v1/config/configurations'),
    api.get<{ total: number }>('/api/v1/config/environments'),
    api.get<{ total: number }>('/api/v1/deploy/jobs'),
    api.get<{ total: number }>('/api/v1/foundation/artifacts/detailed'),
    api.get<{ total: number }>('/api/v1/delivery/projects'),
    api.get<{ total: number }>('/api/v1/foundation/scripts'),
  ])
  stats.value = {
    models: m.data.total || 0,
    assets: i.data.total || 0,
    hosts: h.data.total || 0,
    configs: c.data.total || 0,
    envs: e.data.total || 0,
    jobs: j.data.total || 0,
    artifacts: a.data.total || 0,
    deliveries: d.data.total || 0,
    scripts: s.data.total || 0,
  }
}

onMounted(load)
watch(() => [scope.tenantId, scope.appId, scope.projectId], load)
</script>

<template>
  <div class="ks-page">
    <KsBanner
      :title="scope.currentProject?.name || scope.currentApp?.name || '项目工作台'"
      description="统一管理当前项目的 CMDB 资产主机、多环境配置与参数、软件制品与容器镜像、版本交付流水线、发布编排及基础运维作业。"
      :icon="Activity"
      :badge="scope.currentApp?.name || scope.appId"
    />

    <div class="ks-hub-grid">
      <div class="ki-card ks-hub-card" @click="router.push('/project/assets')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--ok"><GitFork :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.assets }}</span>
        </div>
        <div class="ks-hub-card__title">配置管理数据库 (CMDB)</div>
        <p class="ks-hub-card__desc">纳管 {{ stats.models }} 类模型与 {{ stats.hosts }} 台独立主机，支持双树目录、自动采集与动态分组</p>
        <div class="ks-hub-card__cta"><span>管理资产与主机</span><ArrowRight :size="14" /></div>
      </div>

      <div class="ki-card ks-hub-card" @click="router.push('/project/configs')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--blue"><KeyRound :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.configs }}</span>
        </div>
        <div class="ks-hub-card__title">配置与参数中心</div>
        <p class="ks-hub-card__desc">管理 {{ stats.envs }} 套环境配置与运行参数，支持加密查阅、脱敏跨环境克隆与版本回滚</p>
        <div class="ks-hub-card__cta"><span>管理配置与参数</span><ArrowRight :size="14" /></div>
      </div>

      <div class="ki-card ks-hub-card" @click="router.push('/project/artifacts')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--ok"><Package :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.artifacts }}</span>
        </div>
        <div class="ks-hub-card__title">软件制品与容器镜像</div>
        <p class="ks-hub-card__desc">内容寻址去重存储、数字签名严格验签、正式发版与免命令行 OCI 镜像架构校验推送</p>
        <div class="ks-hub-card__cta"><span>管理制品与镜像</span><ArrowRight :size="14" /></div>
      </div>

      <div class="ki-card ks-hub-card" @click="router.push('/project/delivery')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--blue"><Rocket :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.deliveries }}</span>
        </div>
        <div class="ks-hub-card__title">版本交付中心</div>
        <p class="ks-hub-card__desc">IaC 模板库、K8s 资源规格、三级参数合并预览、证书有效期巡检与 M1/M2/M3 分批交付</p>
        <div class="ks-hub-card__cta"><span>发起版本交付</span><ArrowRight :size="14" /></div>
      </div>

      <div class="ki-card ks-hub-card" @click="router.push('/project/jobs')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--ok"><Workflow :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.jobs }}</span>
        </div>
        <div class="ks-hub-card__title">发布编排与云资源栈</div>
        <p class="ks-hub-card__desc">多阶段并发编排流水线、实时日志、暂停/回滚控制与多云基础设施资源栈管理</p>
        <div class="ks-hub-card__cta"><span>管理发布流水线</span><ArrowRight :size="14" /></div>
      </div>

      <div class="ki-card ks-hub-card" @click="router.push('/project/ops')">
        <div class="ks-hub-card__head">
          <div class="ks-hub-card__icon ks-icon--blue"><TerminalSquare :size="20" /></div>
          <span class="ki-num ks-hub-card__metric">{{ stats.scripts }}</span>
        </div>
        <div class="ks-hub-card__title">基础运维作业</div>
        <p class="ks-hub-card__desc">风控签名运维脚本库、跨节点批量脚本执行、受控文件分发与 TCP 端口连通性拨测</p>
        <div class="ks-hub-card__cta"><span>执行日常运维</span><ArrowRight :size="14" /></div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.ks-hub-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--ki-space-4);
}

@media (max-width: 1024px) {
  .ks-hub-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 680px) {
  .ks-hub-grid {
    grid-template-columns: 1fr;
  }
}

.ks-hub-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  cursor: pointer;
  transition: box-shadow var(--ki-dur-fast) var(--ki-ease),
    border-color var(--ki-dur-fast) var(--ki-ease);
}

.ks-hub-card:hover {
  box-shadow: var(--ki-shadow-hover);
  border-color: var(--ki-brand);
}

.ks-hub-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.ks-hub-card__icon {
  width: 42px;
  height: 42px;
  border-radius: var(--ki-radius-md);
  display: flex;
  align-items: center;
  justify-content: center;
}

.ks-icon--ok {
  background-color: var(--ki-status-ok-subtle);
  color: var(--ki-status-ok-text);
}

.ks-icon--blue {
  background-color: var(--ki-status-running-subtle);
  color: var(--ki-status-running-text);
}

.ks-hub-card__metric {
  font-size: 28px;
  font-weight: var(--ki-fw-bold);
  color: var(--ki-text-primary);
}

.ks-hub-card__title {
  font-size: var(--ki-fs-section);
  font-weight: var(--ki-fw-bold);
  color: var(--ki-text-primary);
}

.ks-hub-card__desc {
  margin: 0;
  font-size: var(--ki-fs-sm);
  color: var(--ki-text-muted);
  flex: 1;
}

.ks-hub-card__cta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--ki-fs-sm);
  font-weight: var(--ki-fw-semibold);
  color: var(--ki-brand);
  padding-top: 8px;
  border-top: 1px solid var(--ki-border-subtle);
}
</style>
