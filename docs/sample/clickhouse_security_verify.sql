-- 网络安全分析查询 (验证 + 威胁检测演示)
-- 用法: cat clickhouse_security_verify.sql | docker exec -i clickhouse-server clickhouse-client --user default --password 123456 --multiquery --format PrettyCompact

SELECT '===== 1. 各表行数 =====' AS info;

SELECT 'security_events'  AS tbl, count() AS rows FROM default.security_events
UNION ALL SELECT 'login_attempts', count() FROM default.login_attempts
UNION ALL SELECT 'network_flows',  count() FROM default.network_flows
UNION ALL SELECT 'ip_blacklist',   count() FROM default.ip_blacklist
UNION ALL SELECT 'firewall_logs', count() FROM default.firewall_logs;

SELECT '===== 2. 安全事件严重等级分布 =====' AS info;

SELECT severity, count() AS cnt
FROM default.security_events
GROUP BY severity
ORDER BY severity;

SELECT '===== 3. Top 攻击源 IP (含行为类型) =====' AS info;

SELECT src_ip, count() AS events, groupArray(DISTINCT event_type) AS attack_types
FROM default.security_events
GROUP BY src_ip
ORDER BY events DESC
LIMIT 5;

SELECT '===== 4. 暴力破解检测: 按 IP+用户 聚合登录尝试 =====' AS info;

SELECT src_ip, username,
       count()              AS attempts,
       countIf(success = 1) AS successes,
       min(attempt_time)    AS first_attempt,
       max(attempt_time)    AS last_attempt
FROM default.login_attempts
GROUP BY src_ip, username
ORDER BY attempts DESC
LIMIT 5;

SELECT '===== 5. C2 回连检测: 流量关联威胁情报 =====' AS info;

SELECT nf.flow_time, nf.src_ip, nf.dst_ip, nf.bytes_sent, bl.threat_type, bl.risk_score
FROM default.network_flows AS nf
INNER JOIN default.ip_blacklist AS bl ON nf.dst_ip = bl.ip
WHERE bl.threat_type = 'c2'
ORDER BY nf.flow_time;

SELECT '===== 6. 关键(Critical)安全事件时间线 =====' AS info;

SELECT event_time, event_type, severity, src_ip, dst_ip, action
FROM default.security_events
WHERE severity = 'critical'
ORDER BY event_time;

SELECT '===== 7. 命中黑名单的防火墙拦截源 =====' AS info;

SELECT fl.log_time, fl.action, fl.src_ip, fl.dst_ip, fl.dst_port, bl.threat_type, bl.risk_score
FROM default.firewall_logs AS fl
INNER JOIN default.ip_blacklist AS bl ON fl.src_ip = bl.ip
ORDER BY fl.log_time;
