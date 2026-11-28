-- +goose Up
-- ============================================================================
-- LiveOps Next Full 8-Domain Enterprise Schema (PostgreSQL 16 + FORCE RLS)
-- ============================================================================

-- 1. IAM Governance: Dictionaries & ORC Change Risk Tickets
CREATE TABLE iam_dictionaries (
    tenant_id   TEXT NOT NULL,
    dict_id     TEXT NOT NULL,
    dict_group  TEXT NOT NULL,
    dict_key    TEXT NOT NULL,
    dict_value  TEXT NOT NULL,
    extra_json  TEXT NOT NULL DEFAULT '{}',
    description TEXT NOT NULL DEFAULT '',
    updated_by  TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    PRIMARY KEY (tenant_id, dict_id),
    UNIQUE (tenant_id, dict_group, dict_key),
    FOREIGN KEY (tenant_id) REFERENCES iam_tenants(tenant_id) ON DELETE CASCADE
);

CREATE TABLE iam_orc_tickets (
    tenant_id     TEXT NOT NULL,
    ticket_id     TEXT NOT NULL,
    ticket_no     TEXT NOT NULL,
    title         TEXT NOT NULL,
    target_env    TEXT NOT NULL DEFAULT 'prod',
    risk_level    TEXT NOT NULL DEFAULT 'MEDIUM',
    status        TEXT NOT NULL DEFAULT 'PENDING',
    valid_from    TEXT NOT NULL,
    valid_until   TEXT NOT NULL,
    requester     TEXT NOT NULL,
    approver      TEXT NOT NULL DEFAULT '',
    approved_at   TEXT NOT NULL DEFAULT '',
    reject_reason TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, ticket_id),
    UNIQUE (tenant_id, ticket_no),
    FOREIGN KEY (tenant_id) REFERENCES iam_tenants(tenant_id) ON DELETE CASCADE
);

-- 2. Dynamic Gateway Runtime Extensions, Call Telemetry Logs & Monitor Views
ALTER TABLE gw_routers ADD COLUMN upstream_url TEXT NOT NULL DEFAULT '';
ALTER TABLE gw_routers ADD COLUMN cb_max_failures INTEGER NOT NULL DEFAULT 5;
ALTER TABLE gw_routers ADD COLUMN cb_open_sec INTEGER NOT NULL DEFAULT 30;

ALTER TABLE gw_routes ADD COLUMN route_key TEXT NOT NULL DEFAULT '';
ALTER TABLE gw_routes ADD COLUMN http_method TEXT NOT NULL DEFAULT 'ANY';
ALTER TABLE gw_routes ADD COLUMN auth_mode TEXT NOT NULL DEFAULT 'OIDC_OR_APPKEY';
ALTER TABLE gw_routes ADD COLUMN allowed_app_ids_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE gw_routes ADD COLUMN rate_burst INTEGER NOT NULL DEFAULT 200;
ALTER TABLE gw_routes ADD COLUMN param_mappings_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE gw_routes ADD COLUMN static_headers_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE gw_routes ADD COLUMN sandbox_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE gw_routes ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;

CREATE TABLE gw_call_logs (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    log_id        TEXT NOT NULL,
    router_id     TEXT NOT NULL,
    route_id      TEXT NOT NULL,
    route_key     TEXT NOT NULL,
    trace_id      TEXT NOT NULL,
    caller_app_id TEXT NOT NULL DEFAULT '',
    method        TEXT NOT NULL,
    request_path  TEXT NOT NULL,
    upstream_code INTEGER NOT NULL DEFAULT 0,
    outcome       TEXT NOT NULL,
    latency_ms    BIGINT NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    occurred_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, log_id),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);
CREATE INDEX idx_gw_call_logs_time ON gw_call_logs (tenant_id, app_id, occurred_at DESC);

CREATE TABLE gw_monitor_views (
    tenant_id   TEXT NOT NULL,
    app_id      TEXT NOT NULL,
    view_id     TEXT NOT NULL,
    view_name   TEXT NOT NULL,
    layout_json TEXT NOT NULL DEFAULT '{}',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, view_id),
    UNIQUE (tenant_id, app_id, view_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

-- 3. CMDB First-Class Hosts, Module Bindings, Processes, OS Users & Dynamic Groups
ALTER TABLE assets_models ADD COLUMN position_x DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE assets_models ADD COLUMN position_y DOUBLE PRECISION NOT NULL DEFAULT 0;

CREATE TABLE cmdb_hosts (
    tenant_id        TEXT NOT NULL,
    app_id           TEXT NOT NULL,
    host_id          TEXT NOT NULL,
    project_id       TEXT NOT NULL DEFAULT '',
    host_name        TEXT NOT NULL,
    inner_ip         TEXT NOT NULL,
    os_arch          TEXT NOT NULL DEFAULT 'linux/amd64',
    os_info          TEXT NOT NULL DEFAULT '',
    kernel_version   TEXT NOT NULL DEFAULT '',
    cpu_cores        INTEGER NOT NULL DEFAULT 0,
    memory_mb        BIGINT NOT NULL DEFAULT 0,
    disk_gb          BIGINT NOT NULL DEFAULT 0,
    agent_id         TEXT NOT NULL DEFAULT '',
    agent_online     INTEGER NOT NULL DEFAULT 0,
    security_area_id TEXT NOT NULL DEFAULT '',
    custom_attrs     TEXT NOT NULL DEFAULT '{}',
    version          BIGINT NOT NULL DEFAULT 1,
    last_scanned_at  TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, host_id),
    UNIQUE (tenant_id, app_id, host_name),
    UNIQUE (tenant_id, app_id, inner_ip),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE cmdb_host_modules (
    tenant_id      TEXT NOT NULL,
    app_id         TEXT NOT NULL,
    host_id        TEXT NOT NULL,
    module_inst_id TEXT NOT NULL,
    bound_at       TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, host_id, module_inst_id),
    FOREIGN KEY (tenant_id, app_id, host_id) REFERENCES cmdb_hosts(tenant_id, app_id, host_id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, app_id, module_inst_id) REFERENCES assets_instances(tenant_id, app_id, instance_id) ON DELETE CASCADE
);

CREATE TABLE cmdb_processes (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    process_id    TEXT NOT NULL,
    proc_name     TEXT NOT NULL,
    match_pattern TEXT NOT NULL,
    listen_port   INTEGER NOT NULL DEFAULT 0,
    protocol      TEXT NOT NULL DEFAULT 'tcp',
    run_user      TEXT NOT NULL DEFAULT '',
    work_path     TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, process_id),
    UNIQUE (tenant_id, app_id, proc_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE cmdb_host_processes (
    tenant_id   TEXT NOT NULL,
    app_id      TEXT NOT NULL,
    host_id     TEXT NOT NULL,
    proc_name   TEXT NOT NULL,
    pid         INTEGER NOT NULL DEFAULT 0,
    listen_port INTEGER NOT NULL DEFAULT 0,
    run_user    TEXT NOT NULL DEFAULT '',
    cmd_line    TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'RUNNING',
    scanned_at  TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, host_id, proc_name, pid),
    FOREIGN KEY (tenant_id, app_id, host_id) REFERENCES cmdb_hosts(tenant_id, app_id, host_id) ON DELETE CASCADE
);

CREATE TABLE cmdb_system_users (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    host_id      TEXT NOT NULL,
    os_username  TEXT NOT NULL,
    uid          INTEGER NOT NULL DEFAULT 0,
    gid          INTEGER NOT NULL DEFAULT 0,
    home_dir     TEXT NOT NULL DEFAULT '',
    shell        TEXT NOT NULL DEFAULT '',
    account_kind TEXT NOT NULL DEFAULT 'app',
    scanned_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, host_id, os_username),
    FOREIGN KEY (tenant_id, app_id, host_id) REFERENCES cmdb_hosts(tenant_id, app_id, host_id) ON DELETE CASCADE
);

CREATE TABLE cmdb_dynamic_groups (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    group_id        TEXT NOT NULL,
    group_name      TEXT NOT NULL,
    target_kind     TEXT NOT NULL DEFAULT 'host',
    model_id        TEXT NOT NULL DEFAULT '',
    conditions_json TEXT NOT NULL DEFAULT '[]',
    description     TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, group_id),
    UNIQUE (tenant_id, app_id, group_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

-- 4. Config 5-Environment Isolation & Global/Service Parameters (for 3-Level Merge)
ALTER TABLE cfg_configurations ADD COLUMN env_tier TEXT NOT NULL DEFAULT 'prod';
ALTER TABLE cfg_configurations ADD COLUMN etag TEXT NOT NULL DEFAULT '';

CREATE TABLE cfg_parameters (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    param_id     TEXT NOT NULL,
    project_id   TEXT NOT NULL DEFAULT '',
    env_tier     TEXT NOT NULL DEFAULT 'prod',
    param_level  TEXT NOT NULL DEFAULT 'global',
    service_name TEXT NOT NULL DEFAULT '',
    param_key    TEXT NOT NULL,
    value_plain  TEXT NOT NULL DEFAULT '',
    value_cipher TEXT NOT NULL DEFAULT '',
    is_secret    INTEGER NOT NULL DEFAULT 0,
    description  TEXT NOT NULL DEFAULT '',
    version      BIGINT NOT NULL DEFAULT 1,
    updated_by   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, param_id),
    UNIQUE (tenant_id, app_id, env_tier, param_level, service_name, param_key),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

-- 5. Delivery Domain: IaC Models, K8s Specs, Encrypted Certs, Kitting Rules & M1/M2/M3 Projects
CREATE TABLE delivery_iac_models (
    tenant_id      TEXT NOT NULL,
    app_id         TEXT NOT NULL,
    iac_model_id   TEXT NOT NULL,
    project_id     TEXT NOT NULL DEFAULT '',
    model_name     TEXT NOT NULL,
    source_kind    TEXT NOT NULL DEFAULT 'iac_ros',
    latest_version TEXT NOT NULL DEFAULT 'v1.0.0',
    template_body  TEXT NOT NULL,
    schema_json    TEXT NOT NULL DEFAULT '{}',
    description    TEXT NOT NULL DEFAULT '',
    version        BIGINT NOT NULL DEFAULT 1,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, iac_model_id),
    UNIQUE (tenant_id, app_id, model_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE delivery_service_specs (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    spec_id         TEXT NOT NULL,
    project_id      TEXT NOT NULL DEFAULT '',
    service_name    TEXT NOT NULL,
    template_match  TEXT NOT NULL DEFAULT '*',
    param_prefix    TEXT NOT NULL,
    cpu_apply_milli INTEGER NOT NULL,
    cpu_limit_milli INTEGER NOT NULL,
    mem_apply_mi    INTEGER NOT NULL,
    mem_limit_mi    INTEGER NOT NULL,
    replicas        INTEGER NOT NULL DEFAULT 1,
    updated_by      TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, spec_id),
    UNIQUE (tenant_id, app_id, service_name, template_match, param_prefix),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE delivery_cert_parameters (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    cert_id         TEXT NOT NULL,
    cert_key        TEXT NOT NULL,
    cert_cipher     TEXT NOT NULL,
    subject_cn      TEXT NOT NULL DEFAULT '',
    issuer_cn       TEXT NOT NULL DEFAULT '',
    serial_hex      TEXT NOT NULL DEFAULT '',
    dns_names_json  TEXT NOT NULL DEFAULT '[]',
    not_before      TEXT NOT NULL,
    expires_at      TEXT NOT NULL,
    sha256_thumb    TEXT NOT NULL DEFAULT '',
    updated_by      TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, cert_id),
    UNIQUE (tenant_id, app_id, cert_key),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE delivery_kitting_rulesets (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    ruleset_id   TEXT NOT NULL,
    ruleset_name TEXT NOT NULL,
    rules_json   TEXT NOT NULL DEFAULT '[]',
    description  TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, ruleset_id),
    UNIQUE (tenant_id, app_id, ruleset_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE delivery_projects (
    tenant_id          TEXT NOT NULL,
    app_id             TEXT NOT NULL,
    delivery_id        TEXT NOT NULL,
    project_id         TEXT NOT NULL DEFAULT '',
    release_name       TEXT NOT NULL,
    release_type       TEXT NOT NULL DEFAULT 'DEPLOY',
    release_version    TEXT NOT NULL,
    env_tier           TEXT NOT NULL DEFAULT 'prod',
    schedule_mode      TEXT NOT NULL DEFAULT 'M2',
    status             TEXT NOT NULL DEFAULT 'CREATED',
    orc_ticket_no      TEXT NOT NULL DEFAULT '',
    wizard_json        TEXT NOT NULL DEFAULT '{}',
    frozen_params_json TEXT NOT NULL DEFAULT '{}',
    preflight_json     TEXT NOT NULL DEFAULT '{}',
    version            BIGINT NOT NULL DEFAULT 1,
    created_by         TEXT NOT NULL DEFAULT '',
    started_at         TEXT NOT NULL DEFAULT '',
    finished_at        TEXT NOT NULL DEFAULT '',
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, delivery_id),
    UNIQUE (tenant_id, app_id, release_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE delivery_tasks (
    tenant_id         TEXT NOT NULL,
    app_id            TEXT NOT NULL,
    delivery_id       TEXT NOT NULL,
    task_id           TEXT NOT NULL,
    service_name      TEXT NOT NULL,
    seq_order         INTEGER NOT NULL DEFAULT 0,
    batch_no          INTEGER NOT NULL DEFAULT 1,
    pause_after       INTEGER NOT NULL DEFAULT 0,
    stage             TEXT NOT NULL DEFAULT 'DEPLOY',
    status            TEXT NOT NULL DEFAULT 'PENDING',
    target_node_id    TEXT NOT NULL DEFAULT '',
    deploy_job_id     TEXT NOT NULL DEFAULT '',
    dialing_url       TEXT NOT NULL DEFAULT '',
    stage_result_json TEXT NOT NULL DEFAULT '{}',
    error_message     TEXT NOT NULL DEFAULT '',
    retry_count       INTEGER NOT NULL DEFAULT 0,
    next_poll_at      TEXT NOT NULL DEFAULT '',
    deadline_at       TEXT NOT NULL DEFAULT '',
    version           BIGINT NOT NULL DEFAULT 1,
    started_at        TEXT NOT NULL DEFAULT '',
    finished_at       TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, delivery_id, task_id),
    FOREIGN KEY (tenant_id, app_id, delivery_id) REFERENCES delivery_projects(tenant_id, app_id, delivery_id) ON DELETE CASCADE
);
CREATE INDEX idx_delivery_tasks_poll ON delivery_tasks (status, next_poll_at);

-- 6. Deploy Domain Extensions: Models, DAG Model Groups, Cloud Accounts & Stacks
ALTER TABLE deploy_edges ADD COLUMN param_mappings_json TEXT NOT NULL DEFAULT '[]';

CREATE TABLE deploy_app_models (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    model_id      TEXT NOT NULL,
    project_id    TEXT NOT NULL DEFAULT '',
    model_name    TEXT NOT NULL,
    model_version TEXT NOT NULL DEFAULT 'v1.0',
    description   TEXT NOT NULL DEFAULT '',
    params_schema TEXT NOT NULL DEFAULT '[]',
    steps_json    TEXT NOT NULL DEFAULT '[]',
    deploy_count  BIGINT NOT NULL DEFAULT 0,
    version       BIGINT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, model_id),
    UNIQUE (tenant_id, app_id, model_name, model_version),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE deploy_model_groups (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    group_id      TEXT NOT NULL,
    project_id    TEXT NOT NULL DEFAULT '',
    group_name    TEXT NOT NULL,
    group_version TEXT NOT NULL DEFAULT 'v1.0',
    env_tier      TEXT NOT NULL DEFAULT 'prod',
    description   TEXT NOT NULL DEFAULT '',
    nodes_json    TEXT NOT NULL DEFAULT '[]',
    edges_json    TEXT NOT NULL DEFAULT '[]',
    version       BIGINT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, group_id),
    UNIQUE (tenant_id, app_id, group_name, group_version),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE deploy_cloud_accounts (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    account_id   TEXT NOT NULL,
    account_name TEXT NOT NULL,
    provider     TEXT NOT NULL,
    region       TEXT NOT NULL DEFAULT '',
    endpoint     TEXT NOT NULL DEFAULT '',
    creds_cipher TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'ACTIVE',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, account_id),
    UNIQUE (tenant_id, app_id, account_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE deploy_resource_stacks (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    stack_id      TEXT NOT NULL,
    project_id    TEXT NOT NULL DEFAULT '',
    account_id    TEXT NOT NULL DEFAULT '',
    stack_name    TEXT NOT NULL,
    engine_kind   TEXT NOT NULL DEFAULT 'terraform',
    template_body TEXT NOT NULL DEFAULT '',
    params_json   TEXT NOT NULL DEFAULT '{}',
    outputs_json  TEXT NOT NULL DEFAULT '{}',
    status        TEXT NOT NULL DEFAULT 'DRAFT',
    last_error    TEXT NOT NULL DEFAULT '',
    version       BIGINT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, stack_id),
    UNIQUE (tenant_id, app_id, stack_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

-- 7. Foundation Domain: BasicOM Scripts/Jobs, SoftStore Ed25519 & Native OCI Push
ALTER TABLE artifact_files ADD COLUMN ed25519_sig TEXT NOT NULL DEFAULT '';
ALTER TABLE artifact_files ADD COLUMN cms_verified INTEGER NOT NULL DEFAULT 0;
ALTER TABLE artifact_files ADD COLUMN dedup_saved_bytes BIGINT NOT NULL DEFAULT 0;

CREATE TABLE foundation_ops_scripts (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    script_id     TEXT NOT NULL,
    project_id    TEXT NOT NULL DEFAULT '',
    script_name   TEXT NOT NULL,
    interpreter   TEXT NOT NULL DEFAULT 'bash',
    content       TEXT NOT NULL,
    sha256        TEXT NOT NULL,
    ed25519_sig   TEXT NOT NULL,
    params_schema TEXT NOT NULL DEFAULT '[]',
    description   TEXT NOT NULL DEFAULT '',
    version       BIGINT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, script_id),
    UNIQUE (tenant_id, app_id, script_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE foundation_basicom_jobs (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    job_id        TEXT NOT NULL,
    project_id    TEXT NOT NULL DEFAULT '',
    job_name      TEXT NOT NULL,
    job_kind      TEXT NOT NULL DEFAULT 'EXEC_SCRIPT',
    script_id     TEXT NOT NULL DEFAULT '',
    artifact_id   TEXT NOT NULL DEFAULT '',
    payload_json  TEXT NOT NULL DEFAULT '{}',
    orc_ticket_no TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'PENDING',
    total_targets INTEGER NOT NULL DEFAULT 0,
    succeeded_cnt INTEGER NOT NULL DEFAULT 0,
    failed_cnt    INTEGER NOT NULL DEFAULT 0,
    created_by    TEXT NOT NULL DEFAULT '',
    started_at    TEXT NOT NULL DEFAULT '',
    finished_at   TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, job_id),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE foundation_basicom_targets (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    job_id       TEXT NOT NULL,
    target_id    TEXT NOT NULL,
    node_id      TEXT NOT NULL,
    hostname     TEXT NOT NULL DEFAULT '',
    exec_task_id TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'PENDING',
    exit_code    INTEGER NOT NULL DEFAULT 0,
    output_text  TEXT NOT NULL DEFAULT '',
    duration_ms  BIGINT NOT NULL DEFAULT 0,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, job_id, target_id),
    FOREIGN KEY (tenant_id, app_id, job_id) REFERENCES foundation_basicom_jobs(tenant_id, app_id, job_id) ON DELETE CASCADE
);

CREATE TABLE foundation_oci_registries (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    registry_id     TEXT NOT NULL,
    name            TEXT NOT NULL,
    registry_url    TEXT NOT NULL,
    username        TEXT NOT NULL DEFAULT '',
    password_cipher TEXT NOT NULL DEFAULT '',
    insecure_tls    INTEGER NOT NULL DEFAULT 0,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, registry_id),
    UNIQUE (tenant_id, app_id, name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE foundation_oci_jobs (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    oci_job_id      TEXT NOT NULL,
    file_id         TEXT NOT NULL,
    source_sha256   TEXT NOT NULL,
    registry_id     TEXT NOT NULL DEFAULT '',
    target_image    TEXT NOT NULL,
    expected_arch   TEXT NOT NULL DEFAULT 'amd64',
    detected_arch   TEXT NOT NULL DEFAULT '',
    detected_os     TEXT NOT NULL DEFAULT '',
    manifest_digest TEXT NOT NULL DEFAULT '',
    layer_count     INTEGER NOT NULL DEFAULT 0,
    dry_run         INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'PENDING',
    error_message   TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, oci_job_id),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

-- 8. Exec / Multi-Zone Relays & Real Zero-Trust Agent Execution Plane
ALTER TABLE nodes_registry ADD COLUMN zone TEXT NOT NULL DEFAULT 'default';
ALTER TABLE nodes_registry ADD COLUMN relay_id TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes_registry ADD COLUMN metrics_json TEXT NOT NULL DEFAULT '{}';

CREATE TABLE exec_relays (
    tenant_id       TEXT NOT NULL,
    app_id          TEXT NOT NULL,
    relay_id        TEXT NOT NULL,
    parent_relay_id TEXT NOT NULL DEFAULT '',
    relay_name      TEXT NOT NULL,
    zone            TEXT NOT NULL DEFAULT 'default',
    endpoint_url    TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'ONLINE',
    cas_hits        BIGINT NOT NULL DEFAULT 0,
    cas_misses      BIGINT NOT NULL DEFAULT 0,
    relay_version   TEXT NOT NULL DEFAULT 'liveops-relay/1.0.0',
    last_seen_at    TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, relay_id),
    UNIQUE (tenant_id, app_id, relay_name),
    FOREIGN KEY (tenant_id, app_id) REFERENCES iam_apps(tenant_id, app_id) ON DELETE CASCADE
);

CREATE TABLE exec_tasks (
    tenant_id     TEXT NOT NULL,
    app_id        TEXT NOT NULL,
    exec_task_id  TEXT NOT NULL,
    node_id       TEXT NOT NULL,
    caller_domain TEXT NOT NULL DEFAULT 'basicom',
    caller_ref_id TEXT NOT NULL DEFAULT '',
    task_kind     TEXT NOT NULL DEFAULT 'EXEC',
    payload_json  TEXT NOT NULL DEFAULT '{}',
    ed25519_sig   TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'QUEUED',
    exit_code     INTEGER NOT NULL DEFAULT 0,
    outputs_json  TEXT NOT NULL DEFAULT '{}',
    output_log    TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    timeout_sec   INTEGER NOT NULL DEFAULT 120,
    created_by    TEXT NOT NULL DEFAULT '',
    started_at    TEXT NOT NULL DEFAULT '',
    finished_at   TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, exec_task_id),
    FOREIGN KEY (tenant_id, app_id, node_id) REFERENCES nodes_registry(tenant_id, app_id, node_id) ON DELETE CASCADE
);
CREATE INDEX idx_exec_tasks_poll ON exec_tasks (node_id, status, created_at);

CREATE TABLE exec_task_logs (
    tenant_id    TEXT NOT NULL,
    app_id       TEXT NOT NULL,
    exec_task_id TEXT NOT NULL,
    seq          BIGINT NOT NULL,
    stream       TEXT NOT NULL DEFAULT 'stdout',
    chunk_text   TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    PRIMARY KEY (tenant_id, app_id, exec_task_id, seq),
    FOREIGN KEY (tenant_id, app_id, exec_task_id) REFERENCES exec_tasks(tenant_id, app_id, exec_task_id) ON DELETE CASCADE
);

-- ============================================================================
-- PostgreSQL 16 FORCE ROW LEVEL SECURITY on All New 8-Domain Tables
-- ============================================================================
-- +goose StatementBegin
DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['iam_dictionaries','iam_orc_tickets'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        EXECUTE format(
            'CREATE POLICY liveops_tenant_isolation ON %I USING (
                COALESCE(current_setting(''app.tenant_id'', true), '''') = ''''
                OR tenant_id = current_setting(''app.tenant_id'', true)
            )',
            tbl
        );
    END LOOP;

    FOREACH tbl IN ARRAY ARRAY[
        'gw_call_logs','gw_monitor_views',
        'cmdb_hosts','cmdb_host_modules','cmdb_processes','cmdb_host_processes','cmdb_system_users','cmdb_dynamic_groups',
        'cfg_parameters',
        'delivery_iac_models','delivery_service_specs','delivery_cert_parameters','delivery_kitting_rulesets','delivery_projects','delivery_tasks',
        'deploy_app_models','deploy_model_groups','deploy_cloud_accounts','deploy_resource_stacks',
        'foundation_ops_scripts','foundation_basicom_jobs','foundation_basicom_targets','foundation_oci_registries','foundation_oci_jobs',
        'exec_relays','exec_tasks','exec_task_logs'
    ] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        EXECUTE format(
            'CREATE POLICY liveops_scope_isolation ON %I USING (
                COALESCE(current_setting(''app.tenant_id'', true), '''') = ''''
                OR (
                    tenant_id = current_setting(''app.tenant_id'', true)
                    AND (
                        COALESCE(current_setting(''app.app_id'', true), '''') = ''''
                        OR app_id = current_setting(''app.app_id'', true)
                    )
                )
            )',
            tbl
        );
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS exec_task_logs;
DROP TABLE IF EXISTS exec_tasks;
DROP TABLE IF EXISTS exec_relays;
DROP TABLE IF EXISTS foundation_oci_jobs;
DROP TABLE IF EXISTS foundation_oci_registries;
DROP TABLE IF EXISTS foundation_basicom_targets;
DROP TABLE IF EXISTS foundation_basicom_jobs;
DROP TABLE IF EXISTS foundation_ops_scripts;
DROP TABLE IF EXISTS deploy_resource_stacks;
DROP TABLE IF EXISTS deploy_cloud_accounts;
DROP TABLE IF EXISTS deploy_model_groups;
DROP TABLE IF EXISTS deploy_app_models;
DROP TABLE IF EXISTS delivery_tasks;
DROP TABLE IF EXISTS delivery_projects;
DROP TABLE IF EXISTS delivery_kitting_rulesets;
DROP TABLE IF EXISTS delivery_cert_parameters;
DROP TABLE IF EXISTS delivery_service_specs;
DROP TABLE IF EXISTS delivery_iac_models;
DROP TABLE IF EXISTS cfg_parameters;
DROP TABLE IF EXISTS cmdb_dynamic_groups;
DROP TABLE IF EXISTS cmdb_system_users;
DROP TABLE IF EXISTS cmdb_host_processes;
DROP TABLE IF EXISTS cmdb_processes;
DROP TABLE IF EXISTS cmdb_host_modules;
DROP TABLE IF EXISTS cmdb_hosts;
DROP TABLE IF EXISTS gw_monitor_views;
DROP TABLE IF EXISTS gw_call_logs;
DROP TABLE IF EXISTS iam_orc_tickets;
DROP TABLE IF EXISTS iam_dictionaries;
