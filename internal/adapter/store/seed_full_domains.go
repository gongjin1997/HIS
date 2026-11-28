package store

import (
	"context"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/db"
)

// SeedFullDomains idempotently ensures all 8 LiveOps domains have baseline permissions, dictionaries,
// ORC window, CMDB hosts/dynamic groups, 3-level params, IaC/specs/certs/kitting/delivery, DAG model groups,
// BasicOM scripts, and multi-zone relay metadata. Safe on both fresh and migrated databases.
func (r *Repo) SeedFullDomains(ctx context.Context) error {
	now := r.Now()
	nowStr := formatTime(now)

	return r.db.WithTx(ctx, func(ctx context.Context, tx *db.Tx) error {
		// 1. Ensure all 8-domain permissions exist
		extraPerms := []domain.Permission{
			{PermCode: auth.PermIAMORC, Domain: "iam", Name: "ORC 变更门禁", Description: "提交、审批和校验生产变更工单"},
			{PermCode: auth.PermIAMSysWrite, Domain: "iam", Name: "系统字典治理", Description: "维护平台数据字典与全局治理配置"},
			{PermCode: auth.PermAssetsScan, Domain: "assets", Name: "CMDB 资产采集", Description: "向在线节点下发白名单只读资产采集任务"},
			{PermCode: auth.PermDeliveryRead, Domain: "delivery", Name: "交付平台只读", Description: "查看 IaC 模型、K8s 规格、证书与交付单"},
			{PermCode: auth.PermDeliveryWrite, Domain: "delivery", Name: "交付模型与规格管理", Description: "维护 IaC 模板、规格矩阵、加密证书与齐套规则"},
			{PermCode: auth.PermDeliveryExec, Domain: "delivery", Name: "版本交付调度执行", Description: "执行预检、启动、暂停恢复与取消 M1/M2/M3 交付单"},
			{PermCode: auth.PermDeployModelWrite, Domain: "deploy", Name: "DAG 编排模型维护", Description: "维护应用模型与显式 DAG 编排组"},
			{PermCode: auth.PermDeployStackExec, Domain: "deploy", Name: "云资源栈编排", Description: "管理云账号与声明式资源栈供给"},
			{PermCode: auth.PermFoundationRead, Domain: "foundation", Name: "基础运维与制品只读", Description: "查看运维脚本、作业记录、软件仓与 OCI 镜像任务"},
			{PermCode: auth.PermFoundationWrite, Domain: "foundation", Name: "软件仓与脚本维护", Description: "登记签名脚本、上传/验签 CAS 制品与配置镜像仓库"},
			{PermCode: auth.PermFoundationExec, Domain: "foundation", Name: "基础运维作业执行", Description: "批量下发脚本作业、文件分发与受控 TCP 端口探测"},
			{PermCode: auth.PermFoundationOCI, Domain: "foundation", Name: "原生 OCI 镜像推送", Description: "执行零 CLI 架构校验与 OCI 镜像推送"},
			{PermCode: auth.PermGatewaySandbox, Domain: "gateway", Name: "网关沙箱在线调试", Description: "通过防 SSRF 沙箱调试已注册动态路由"},
		}
		for _, p := range extraPerms {
			if _, err := tx.Exec(ctx,
				`INSERT INTO iam_perms (perm_code, domain, name, description) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				p.PermCode, p.Domain, p.Name, p.Description,
			); err != nil {
				return err
			}
		}

		// Grant workspace-operator full day-to-day permissions across all 8 domains
		opExtraPerms := []string{
			auth.PermIAMORC, auth.PermAssetsScan,
			auth.PermDeliveryRead, auth.PermDeliveryWrite, auth.PermDeliveryExec,
			auth.PermDeployModelWrite, auth.PermDeployStackExec,
			auth.PermFoundationRead, auth.PermFoundationWrite, auth.PermFoundationExec, auth.PermFoundationOCI,
			auth.PermGatewaySandbox,
		}
		for _, code := range opExtraPerms {
			_, _ = tx.Exec(ctx, `INSERT INTO iam_role_perms (role_id, perm_code) VALUES ('role-workspace-op', ?) ON CONFLICT DO NOTHING`, code)
		}
		for _, code := range []string{auth.PermDeliveryRead, auth.PermFoundationRead} {
			_, _ = tx.Exec(ctx, `INSERT INTO iam_role_perms (role_id, perm_code) VALUES ('role-auditor', ?) ON CONFLICT DO NOTHING`, code)
		}

		// Only seed starter business entities once (check delivery_service_specs)
		var existing int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM delivery_service_specs`).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}

		// Ensure default-tenant & his-core exist before seeding business entities
		var tenantExists int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM iam_apps WHERE tenant_id='default-tenant' AND app_id='his-core'`).Scan(&tenantExists); err != nil {
			return err
		}
		if tenantExists == 0 {
			return nil
		}

		// 2. Seed IAM Dictionaries & Approved ORC Change Window Ticket
		dicts := []struct{ id, grp, k, v, desc string }{
			{"dict-env-prod", "env_tier", "prod", "生产环境", "核心临床生产变更需携带审批通过的 ORC 工单"},
			{"dict-env-uat", "env_tier", "uat", "用户验收环境", "预发布与业务验收隔离环境"},
			{"dict-env-dev", "env_tier", "dev", "开发环境", "日常迭代与集成测试环境"},
			{"dict-sched-m1", "schedule_mode", "M1", "M1 串行预装", "单服务严格串行，仅执行部署阶段"},
			{"dict-sched-m2", "schedule_mode", "M2", "M2 串行全闭环", "部署→启动检查→拨测三阶段全通过再推进下一服务"},
			{"dict-sched-m3", "schedule_mode", "M3", "M3 并行极速发布", "全服务并发三阶段独立推进"},
		}
		for _, d := range dicts {
			_, _ = tx.Exec(ctx,
				`INSERT INTO iam_dictionaries (tenant_id, dict_id, dict_group, dict_key, dict_value, extra_json, description, updated_by, created_at, updated_at)
				 VALUES ('default-tenant', ?, ?, ?, ?, '{}', ?, 'usr-admin', ?, ?) ON CONFLICT DO NOTHING`,
				d.id, d.grp, d.k, d.v, d.desc, nowStr, nowStr,
			)
		}
		validFrom := formatTime(now.Add(-2 * time.Hour))
		validUntil := formatTime(now.Add(720 * time.Hour))
		_, _ = tx.Exec(ctx,
			`INSERT INTO iam_orc_tickets (tenant_id, ticket_id, ticket_no, title, target_env, risk_level, status, valid_from, valid_until, requester, approver, approved_at, reject_reason, created_at, updated_at)
			 VALUES ('default-tenant','orc-baseline-01','CHG-2026-0001','HIS 核心业务月度常规变更窗口','prod','MEDIUM','APPROVED',?,?,'usr-operator','usr-admin',?,'',?,?) ON CONFLICT DO NOTHING`,
			validFrom, validUntil, nowStr, nowStr, nowStr,
		)

		// 3. Upgrade seeded Gateway Routes with route_key & router circuit breaker metadata
		_, _ = tx.Exec(ctx,
			`UPDATE gw_routers SET upstream_url='http://127.0.0.1:8080', cb_max_failures=5, cb_open_sec=30 WHERE tenant_id='default-tenant' AND app_id='his-core' AND router_id='rtr-edge-main'`,
		)
		_, _ = tx.Exec(ctx,
			`UPDATE gw_routes SET route_key='his-outpatient', http_method='ANY', auth_mode='OIDC_OR_APPKEY', rate_burst=200, sandbox_enabled=1, enabled=1 WHERE tenant_id='default-tenant' AND app_id='his-core' AND route_id='rt-outpatient'`,
		)
		_, _ = tx.Exec(ctx,
			`UPDATE gw_routes SET route_key='his-inpatient', http_method='ANY', auth_mode='OIDC_OR_APPKEY', rate_burst=200, sandbox_enabled=1, enabled=1 WHERE tenant_id='default-tenant' AND app_id='his-core' AND route_id='rt-inpatient'`,
		)

		// 4. Seed CMDB First-Class Hosts, Module Bindings & Dynamic Group
		_, _ = tx.Exec(ctx,
			`INSERT INTO cmdb_hosts (tenant_id, app_id, host_id, project_id, host_name, inner_ip, os_arch, os_info, kernel_version, cpu_cores, memory_mb, disk_gb, agent_id, agent_online, security_area_id, custom_attrs, version, last_scanned_at, created_at, updated_at) VALUES
			 ('default-tenant','his-core','hst-his-01','prod-clinical','his-app-node-01','10.20.1.11','linux/amd64','Rocky Linux 9.4','5.14.0-427.el9.x86_64',32,131072,1024,'',0,'inst-sec-core','{"rack":"A-04","env":"prod"}',1,?,?,?),
			 ('default-tenant','his-core','hst-his-02','prod-clinical','his-app-node-02','10.20.1.12','linux/amd64','Rocky Linux 9.4','5.14.0-427.el9.x86_64',32,131072,1024,'',0,'inst-sec-core','{"rack":"A-05","env":"prod"}',1,?,?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr, nowStr, nowStr, nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO cmdb_host_modules (tenant_id, app_id, host_id, module_inst_id, bound_at) VALUES
			 ('default-tenant','his-core','hst-his-01','inst-mod-reg',?),
			 ('default-tenant','his-core','hst-his-02','inst-mod-ord',?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO cmdb_dynamic_groups (tenant_id, app_id, group_id, group_name, target_kind, model_id, conditions_json, description, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','dgrp-prod-amd64','生产 x86_64 核心节点组','host','m_host','[{"field":"os_arch","operator":"eq","value":"linux/amd64"},{"field":"cpu_cores","operator":"gte","value":"16"}]','自动匹配生产环境 16 核以上的 linux/amd64 计算节点','usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr,
		)

		// 5. Seed Global & Service Config Parameters (driving authoritative 3-level merge)
		dbPassCipher := ""
		if r.codec != nil {
			if ct, err := r.codec.Seal([]byte("HisProd#Kms2026!"), []byte("default-tenant:his-core:param:prod:global::DB_PASSWORD")); err == nil {
				dbPassCipher = ct
			}
		}
		_, _ = tx.Exec(ctx,
			`INSERT INTO cfg_parameters (tenant_id, app_id, param_id, project_id, env_tier, param_level, service_name, param_key, value_plain, value_cipher, is_secret, description, version, updated_by, created_at, updated_at) VALUES
			 ('default-tenant','his-core','prm-g-01','prod-clinical','prod','global','','LOG_LEVEL','info','',0,'全局默认日志级别',1,'usr-admin',?,?),
			 ('default-tenant','his-core','prm-g-02','prod-clinical','prod','global','','DB_POOL_MAX','32','',0,'全局默认连接池上限',1,'usr-admin',?,?),
			 ('default-tenant','his-core','prm-g-03','prod-clinical','prod','global','','DB_PASSWORD','',?,1,'全局 KMS 信封加密数据库口令',1,'usr-admin',?,?),
			 ('default-tenant','his-core','prm-s-01','prod-clinical','prod','service','order-core','DB_POOL_MAX','96','',0,'医嘱核心服务覆写连接池（Service > Global）',1,'usr-admin',?,?),
			 ('default-tenant','his-core','prm-s-02','prod-clinical','prod','service','order-core','spec@orderCPU','500m','',0,'将被最高优先级 Spec 层覆写的演示参数',1,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr, nowStr, nowStr, dbPassCipher, nowStr, nowStr, nowStr, nowStr, nowStr, nowStr,
		)

		// 6. Seed Delivery IaC Model, K8s Service Specs, Real X.509 Cert, Kitting Ruleset & Starter Delivery Project
		iacYAML := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: order-core\nspec:\n  replicas: ${spec@orderReplicas}\n  template:\n    spec:\n      containers:\n        - name: order-core\n          resources:\n            requests:\n              cpu: ${spec@orderCPU}\n              memory: ${spec@orderMemory}\n            limits:\n              cpu: ${spec@orderCPULimit}\n              memory: ${spec@orderMemoryLimit}\n"
		_, _ = tx.Exec(ctx,
			`INSERT INTO delivery_iac_models (tenant_id, app_id, iac_model_id, project_id, model_name, source_kind, latest_version, template_body, schema_json, description, version, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','iac-order-core','prod-clinical','his-order-core-deployment','iac_ros','v1.0.0',?,'{"service":"order-core"}','医嘱核心服务标准 K8s 部署模板',1,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			iacYAML, nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO delivery_service_specs (tenant_id, app_id, spec_id, project_id, service_name, template_match, param_prefix, cpu_apply_milli, cpu_limit_milli, mem_apply_mi, mem_limit_mi, replicas, updated_by, created_at, updated_at) VALUES
			 ('default-tenant','his-core','spc-order-core','prod-clinical','order-core','his-order-core*','order',1000,2000,1024,2048,3,'usr-admin',?,?),
			 ('default-tenant','his-core','spc-reg-gw','prod-clinical','registration-api','his-reg*','reg',500,1000,512,1024,2,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr, nowStr, nowStr,
		)
		if pemBytes, err := crypto.GenerateSelfSignedCertPEM("gateway.his.local", []string{"gateway.his.local", "*.clinical.svc.local"}, 120); err == nil {
			if meta, merr := crypto.ParseCertMetadata(pemBytes, now); merr == nil {
				certCipher := ""
				if r.codec != nil {
					certCipher, _ = r.codec.Seal(pemBytes, []byte("default-tenant:his-core:cert:his-gateway-tls"))
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO delivery_cert_parameters (tenant_id, app_id, cert_id, cert_key, cert_cipher, subject_cn, issuer_cn, serial_hex, dns_names_json, not_before, expires_at, sha256_thumb, updated_by, created_at, updated_at)
					 VALUES ('default-tenant','his-core','crt-his-gw','his-gateway-tls',?,?,?,?,?,?,?,?,?,'usr-admin',?,?) ON CONFLICT DO NOTHING`,
					certCipher, meta.SubjectCN, meta.IssuerCN, meta.SerialHex, marshalJSON(meta.DNSNames),
					formatTime(meta.NotBefore), formatTime(meta.NotAfter), meta.SHA256Thumb, nowStr, nowStr,
				)
			}
		}
		_, _ = tx.Exec(ctx,
			`INSERT INTO delivery_kitting_rulesets (tenant_id, app_id, ruleset_id, ruleset_name, rules_json, description, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','kit-his-std','HIS 标准版本齐套规则','[{"rule_name":"核心二进制包","artifact_key":"order-core-bin","path_pattern":"{deploy_version}/{arch}/order-core.tar.gz","split_rule":"arch","target_type":"CAS_FILE"},{"rule_name":"核心镜像归档","artifact_key":"order-core-oci","path_pattern":"{deploy_version}/{arch}/order-core-oci.tar","split_rule":"arch","target_type":"OCI_IMAGE"}]','按发布版本与目标 CPU 架构自动展开齐套制品路径','usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr,
		)

		// 7. Seed Deploy App Model & Explicit DAG Model Group
		_, _ = tx.Exec(ctx,
			`INSERT INTO deploy_app_models (tenant_id, app_id, model_id, project_id, model_name, model_version, description, params_schema, steps_json, deploy_count, version, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','amdl-order-core','prod-clinical','医嘱服务标准发布模型','v2.0','包含预检、配置同步、脚本升级与健康探针的标准发布模型','[{"key":"RELEASE_VER","default":"v4.3.0"}]','[{"step_key":"preflight","name":"环境与配置预检","step_type":"CHECK","enabled":true,"timeout_sec":120},{"step_key":"rollout","name":"服务滚动更新","step_type":"exec_script","enabled":true,"timeout_sec":300},{"step_key":"verify","name":"健康状态探活","step_type":"VERIFY","enabled":true,"timeout_sec":120}]',1,1,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO deploy_model_groups (tenant_id, app_id, group_id, project_id, group_name, group_version, env_tier, description, nodes_json, edges_json, version, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','dgrp-his-release','prod-clinical','HIS 核心多阶段 DAG 发布编排','v2.0','prod','数据库迁移与配置冻结并行汇聚至应用发布与健康探活','[{"node_key":"db_check","name":"数据库Schema预检","step_type":"CHECK","timeout_sec":180,"on_failure":"ABORT_DOWNSTREAM"},{"node_key":"cfg_sync","name":"配置快照校验","step_type":"config_sync","timeout_sec":180,"on_failure":"ABORT_DOWNSTREAM"},{"node_key":"app_verify","name":"核心服务发布与验收","step_type":"VERIFY","timeout_sec":300,"on_failure":"ABORT_DOWNSTREAM"}]','[{"from_node":"db_check","to_node":"app_verify","param_mappings":[{"from_output":"taskKey","to_input":"UPSTREAM_DB_STEP"}]},{"from_node":"cfg_sync","to_node":"app_verify","param_mappings":[{"from_output":"taskKey","to_input":"UPSTREAM_CFG_STEP"}]}]',1,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr,
		)

		// 8. Seed BasicOM Signed Ops Scripts & Multi-Zone Relay + Host Group
		healthScript := "#!/usr/bin/env bash\nset -euo pipefail\necho \"[LiveOps HealthCheck] host=$(hostname) kernel=$(uname -r) time=$(date -u +%FT%TZ)\"\nuptime\ndf -h / | tail -n 1\nif [ -n \"${LIVEOPS_OUTPUT_FILE:-}\" ]; then\n  printf '{\"hostname\":\"%s\",\"healthy\":true}\n' \"$(hostname)\" > \"$LIVEOPS_OUTPUT_FILE\"\nfi\n"
		hDigest := crypto.SHA256Hex([]byte(healthScript))
		hSig := ""
		if r.codec != nil {
			hSig = r.codec.SignBytes([]byte(hDigest))
		}
		_, _ = tx.Exec(ctx,
			`INSERT INTO foundation_ops_scripts (tenant_id, app_id, script_id, project_id, script_name, interpreter, content, sha256, ed25519_sig, params_schema, description, version, created_by, created_at, updated_at)
			 VALUES ('default-tenant','his-core','scr-host-health','prod-clinical','主机健康与磁盘巡检脚本','bash',?,?,?,'[]','只读采集主机负载与根分区容量，并通过 LIVEOPS_OUTPUT_FILE 输出结构化健康状态',1,'usr-admin',?,?)
			 ON CONFLICT DO NOTHING`,
			healthScript, hDigest, hSig, nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO exec_relays (tenant_id, app_id, relay_id, parent_relay_id, relay_name, zone, endpoint_url, status, cas_hits, cas_misses, relay_version, last_seen_at, created_at, updated_at)
			 VALUES ('default-tenant','his-core','rly-dc-a-01','','relay-dc-a-primary','dc-a','http://127.0.0.1:8443','ONLINE',0,0,'liveops-relay/1.0.0',?,?,?)
			 ON CONFLICT DO NOTHING`,
			nowStr, nowStr, nowStr,
		)
		_, _ = tx.Exec(ctx,
			`INSERT INTO nodes_host_groups (tenant_id, app_id, group_id, name, description, created_at)
			 VALUES ('default-tenant','his-core','hgrp-clinical-core','核心临床计算节点组','承载挂号结算与电子医嘱的零信任执行主机组',?)
			 ON CONFLICT DO NOTHING`,
			nowStr,
		)

		return nil
	})
}
