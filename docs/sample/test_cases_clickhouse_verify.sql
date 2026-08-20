-- ============================================================
-- 测试用例 SQL 模式验证 (ClickHouse 方言)
-- 验证 test_cases_clickhouse_security.json 中的关键 SQL 模式可执行
-- ============================================================

-- TC-CKS-001: 各严重级别事件数量 (Enum8 分组 + count())
SELECT '=== TC-CKS-001 severity count ===' AS section;
SELECT severity, count() FROM security_events GROUP BY severity ORDER BY severity;

-- TC-CKS-002: 近7天每日事件趋势 (toDate + now() - INTERVAL + 时间过滤)
SELECT '=== TC-CKS-002 daily trend ===' AS section;
SELECT toDate(event_time) AS d, count() FROM security_events WHERE event_time >= now() - INTERVAL 7 DAY GROUP BY d ORDER BY d;

-- TC-CKS-003: TOP5 事件类型 (ORDER BY count() DESC LIMIT)
SELECT '=== TC-CKS-003 top5 event_type ===' AS section;
SELECT event_type, count() FROM security_events GROUP BY event_type ORDER BY count() DESC LIMIT 5;

-- TC-CKS-004: critical 事件列表 (Enum8 字符串等值过滤)
SELECT '=== TC-CKS-004 critical events ===' AS section;
SELECT event_time, event_type, src_ip, dst_ip, signature FROM security_events WHERE severity = 'critical' ORDER BY event_time;

-- TC-CKS-009: 登录成功率 (countIf 条件计数 + round)
SELECT '=== TC-CKS-009 success rate ===' AS section;
SELECT round(countIf(success = 1) / count() * 100, 2) AS success_rate FROM login_attempts;

-- TC-CKS-010: 每日成功失败对比 (countIf 双序列 + toDate)
SELECT '=== TC-CKS-010 daily success/fail ===' AS section;
SELECT toDate(attempt_time) AS d, countIf(success = 1) AS success_cnt, countIf(success = 0) AS failed_cnt FROM login_attempts GROUP BY d ORDER BY d;

-- TC-CKS-016: 源IP总字节数 (sum + UInt64 算术)
SELECT '=== TC-CKS-016 top bytes src_ip ===' AS section;
SELECT src_ip, sum(bytes_sent + bytes_recv) AS total_bytes FROM network_flows GROUP BY src_ip ORDER BY total_bytes DESC;

-- TC-CKS-022: 风险评分>=90 计数 (UInt8 数值过滤)
SELECT '=== TC-CKS-022 risk_score>=90 ===' AS section;
SELECT count() FROM ip_blacklist WHERE risk_score >= 90;

-- TC-CKS-026: 入站拦截源IP (Enum8 复合条件 + IPv4 分组)
SELECT '=== TC-CKS-026 inbound deny src_ip ===' AS section;
SELECT src_ip, count() FROM firewall_logs WHERE direction = 'inbound' AND action = 'deny' GROUP BY src_ip ORDER BY count() DESC;

-- TC-CKS-027: 安全事件 JOIN 威胁情报 (IPv4 类型 JOIN)
SELECT '=== TC-CKS-027 events JOIN blacklist ===' AS section;
SELECT b.ip, b.threat_type, b.country, count() AS cnt FROM security_events AS s JOIN ip_blacklist AS b ON s.src_ip = b.ip GROUP BY b.ip, b.threat_type, b.country ORDER BY cnt DESC;

-- TC-CKS-029: C2 回连流量 JOIN 黑名单 (dst_ip JOIN + c2 过滤)
SELECT '=== TC-CKS-029 c2 flows JOIN ===' AS section;
SELECT f.src_ip, f.dst_ip, b.threat_type, b.risk_score, count() AS flows FROM network_flows AS f JOIN ip_blacklist AS b ON f.dst_ip = b.ip WHERE b.threat_type = 'c2' GROUP BY f.src_ip, f.dst_ip, b.threat_type, b.risk_score ORDER BY flows DESC;
