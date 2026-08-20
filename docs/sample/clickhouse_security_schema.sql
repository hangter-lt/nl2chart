-- ============================================================
-- 网络安全测试库: 表结构与示例数据
-- 库: default  |  设计目标: 入侵检测 / 登录审计 / 流量分析 /
--                       威胁情报 / 防火墙日志
-- ============================================================

-- 1. 安全事件表 (IDS / SIEM 告警)
CREATE TABLE IF NOT EXISTS default.security_events (
    id            UInt64,
    event_time    DateTime,
    event_type    LowCardinality(String),          -- port_scan / brute_force / exploit / malware_c2 / ddos / sql_injection / policy_violation
    severity      Enum8('info'=1,'low'=2,'medium'=3,'high'=4,'critical'=5),
    src_ip        IPv4,
    dst_ip        IPv4,
    src_port      UInt16,
    dst_port      UInt16,
    protocol      LowCardinality(String),         -- TCP / UDP / ICMP
    action        Enum8('allowed'=1,'blocked'=2,'alerted'=3),
    signature     String,
    description   String,
    src_country   LowCardinality(String)
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(event_time)
ORDER BY (event_time, severity, src_ip);

-- 2. 登录尝试表 (认证审计)
CREATE TABLE IF NOT EXISTS default.login_attempts (
    id            UInt64,
    attempt_time  DateTime,
    username      String,
    src_ip        IPv4,
    success       UInt8,                          -- 0 失败 / 1 成功
    auth_method   LowCardinality(String),         -- password / ssh_key / mfa
    user_agent    String,
    src_country   LowCardinality(String)
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(attempt_time)
ORDER BY (attempt_time, username, src_ip);

-- 3. 网络流量表 (NetFlow)
CREATE TABLE IF NOT EXISTS default.network_flows (
    flow_time     DateTime,
    src_ip        IPv4,
    dst_ip        IPv4,
    src_port      UInt16,
    dst_port      UInt16,
    protocol      LowCardinality(String),
    bytes_sent    UInt64,
    bytes_recv    UInt64,
    packets       UInt32,
    duration_ms   UInt32,
    action        Enum8('allowed'=1,'blocked'=2)
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(flow_time)
ORDER BY (flow_time, dst_ip, src_ip);

-- 4. IP 黑名单 / 威胁情报
CREATE TABLE IF NOT EXISTS default.ip_blacklist (
    ip            IPv4,
    threat_type   LowCardinality(String),         -- botnet / scanner / c2 / phishing / ddos_source
    risk_score    UInt8,                          -- 0-100
    first_seen    DateTime,
    last_seen     DateTime,
    country       LowCardinality(String),
    source        LowCardinality(String)          -- abuseipdb / feodo / local_siem
) ENGINE = ReplacingMergeTree(last_seen)
ORDER BY (ip, threat_type);

-- 5. 防火墙日志
CREATE TABLE IF NOT EXISTS default.firewall_logs (
    log_time      DateTime,
    action        Enum8('allow'=1,'deny'=2),
    direction     LowCardinality(String),         -- inbound / outbound
    src_ip        IPv4,
    dst_ip        IPv4,
    src_port      UInt16,
    dst_port      UInt16,
    protocol      LowCardinality(String),
    interface     LowCardinality(String),
    rule_id       UInt32
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(log_time)
ORDER BY (log_time, action, src_ip);

-- ============================================================
-- 示例数据
-- ============================================================

-- 1. 安全事件 (一次端口扫描 -> 暴力破解 -> 提权 -> C2 回连 的攻击链)
INSERT INTO default.security_events
(id, event_time, event_type, severity, src_ip, dst_ip, src_port, dst_port, protocol, action, signature, description, src_country) VALUES
(1,  '2026-08-19 02:14:05', 'port_scan',    'high',     '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'blocked',  'ET SCAN SSH brute force',         'SSH 服务端口扫描',            'RU'),
(2,  '2026-08-19 02:14:06', 'port_scan',    'medium',   '45.227.10.5',   '192.168.1.10', 51423, 80,    'TCP', 'blocked',  'ET SCAN Nmap HTTP scan',          'HTTP 端口探测',                'RU'),
(3,  '2026-08-19 02:14:07', 'port_scan',    'medium',   '45.227.10.5',   '192.168.1.10', 51423, 3306,  'TCP', 'blocked',  'ET SCAN MySQL port probe',         'MySQL 端口探测',                'RU'),
(4,  '2026-08-19 02:14:08', 'port_scan',    'low',      '45.227.10.5',   '192.168.1.10', 51423, 6379,  'TCP', 'blocked',  'ET SCAN Redis port probe',         'Redis 端口探测',                'RU'),
(5,  '2026-08-19 02:30:11', 'brute_force',  'high',     '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'alerted',  'ET SSH brute force attack',       'SSH 暴力破解 root 账户',         'RU'),
(6,  '2026-08-19 02:30:12', 'brute_force',  'high',     '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'alerted',  'ET SSH brute force attack',       'SSH 暴力破解 (连续失败)',         'RU'),
(7,  '2026-08-19 02:30:13', 'brute_force',  'high',     '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'alerted',  'ET SSH brute force attack',       'SSH 暴力破解 (连续失败)',         'RU'),
(8,  '2026-08-19 02:31:40', 'brute_force',  'critical', '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'alerted',  'ET SSH successful brute force',   'SSH 暴力破解成功突破',            'RU'),
(9,  '2026-08-19 02:45:22', 'exploit',      'critical', '45.227.10.5',   '192.168.1.10', 51423, 80,    'TCP', 'alerted',  'ET WEB CVE-2024-1234 RCE',        'Web 服务远程代码执行漏洞利用',     'RU'),
(10, '2026-08-19 02:46:10', 'policy_violation','high',  '45.227.10.5',   '192.168.1.20', 51423, 5432,  'TCP', 'blocked',  'Privilege escalation attempt',     '提权尝试访问数据库',              'RU'),
(11, '2026-08-19 03:05:00', 'malware_c2',   'critical', '192.168.1.20',  '45.227.10.5',  49152, 8443,  'TCP', 'alerted',  'ET MALWARE C2 beacon',            '失陷主机向 C2 服务器回连',         'CN'),
(12, '2026-08-19 03:05:30', 'malware_c2',   'high',     '192.168.1.20',  '45.227.10.5',  49152, 8443,  'TCP', 'alerted',  'ET MALWARE C2 heartbeat',         'C2 心跳包(周期性)',               'CN'),
(13, '2026-08-19 03:06:00', 'malware_c2',   'high',     '192.168.1.20',  '45.227.10.5',  49152, 8443,  'TCP', 'alerted',  'ET MALWARE C2 heartbeat',         'C2 心跳包(周期性)',               'CN'),
(14, '2026-08-19 08:20:15', 'ddos',         'critical', '193.32.162.105','192.168.1.10', 0,     80,    'TCP', 'alerted',  'ET DDOS SYN flood',               'SYN 洪水攻击 Web 服务',           'NL'),
(15, '2026-08-19 08:20:16', 'ddos',         'critical', '193.32.162.106','192.168.1.10', 0,     80,    'TCP', 'alerted',  'ET DDOS SYN flood',               'SYN 洪水攻击 Web 服务',           'NL'),
(16, '2026-08-19 08:20:17', 'ddos',         'critical', '193.32.162.107','192.168.1.10', 0,     80,    'TCP', 'alerted',  'ET DDOS SYN flood',               'SYN 洪水攻击 Web 服务',           'NL'),
(17, '2026-08-19 10:05:42', 'sql_injection','critical', '185.220.101.47','192.168.1.10', 33210, 80,    'TCP', 'blocked',  'ET WEB SQL injection attempt',    'SQL 注入攻击 /login.php',         'DE'),
(18, '2026-08-19 10:05:43', 'sql_injection','high',     '185.220.101.47','192.168.1.10', 33210, 80,    'TCP', 'blocked',  'ET WEB SQL injection attempt',    'SQL 注入攻击 UNION SELECT',        'DE'),
(19, '2026-08-19 11:00:00', 'port_scan',    'low',      '45.155.205.233','192.168.1.30', 60000, 443,   'TCP', 'alerted',  'ET SCAN TLS port probe',          'TLS 端口探测',                   'US'),
(20, '2026-08-19 23:55:00', 'malware_c2',   'high',     '192.168.1.20',  '45.227.10.5',  49152, 8443,  'TCP', 'alerted',  'ET MALWARE C2 heartbeat',         'C2 心跳包(周期性)',               'CN'),
(21, '2026-08-20 02:05:00', 'malware_c2',   'high',     '192.168.1.20',  '45.227.10.5',  49152, 8443,  'TCP', 'alerted',  'ET MALWARE C2 heartbeat',         'C2 心跳包(周期性)',               'CN'),
(22, '2026-08-20 02:30:00', 'brute_force',  'medium',   '23.94.250.18',  '192.168.1.10', 41022, 22,    'TCP', 'alerted',  'ET SSH brute force attack',       'SSH 暴力破解 admin 账户',          'US'),
(23, '2026-08-20 02:30:01', 'brute_force',  'medium',   '23.94.250.18',  '192.168.1.10', 41022, 22,    'TCP', 'alerted',  'ET SSH brute force attack',       'SSH 暴力破解 admin 账户',          'US'),
(24, '2026-08-20 03:10:00', 'exploit',      'critical', '23.94.250.18',  '192.168.1.30', 41022, 3389,  'TCP', 'blocked',  'ET EXPLOIT BlueKeep RDP',        'RDP BlueKeep 漏洞利用尝试',        'US'),
(25, '2026-08-20 09:15:00', 'policy_violation','medium','192.168.1.101', '45.227.10.5',  49200, 8443,  'TCP', 'alerted',  'Unauthorized outbound C2',       '内网主机外连已知 C2 IP',           'CN');

-- 2. 登录尝试 (暴力破解 admin, 最终突破; 加正常用户登录)
INSERT INTO default.login_attempts
(id, attempt_time, username, src_ip, success, auth_method, user_agent, src_country) VALUES
(1,  '2026-08-19 02:30:11', 'root',  '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(2,  '2026-08-19 02:30:12', 'root',  '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(3,  '2026-08-19 02:30:13', 'root',  '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(4,  '2026-08-19 02:30:14', 'root',  '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(5,  '2026-08-19 02:30:15', 'admin', '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(6,  '2026-08-19 02:30:16', 'admin', '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(7,  '2026-08-19 02:31:10', 'root',  '45.227.10.5',   0, 'password', 'PuTTY_release_0.76',   'RU'),
(8,  '2026-08-19 02:31:40', 'root',  '45.227.10.5',   1, 'password', 'PuTTY_release_0.76',   'RU'),
(9,  '2026-08-19 09:00:00', 'alice', '192.168.1.100', 1, 'ssh_key',  'OpenSSH_9.0',           'CN'),
(10, '2026-08-19 09:05:00', 'bob',   '192.168.1.101', 1, 'mfa',      'OpenSSH_9.0',           'CN'),
(11, '2026-08-19 09:10:00', 'alice', '192.168.1.100', 0, 'password', 'OpenSSH_9.0',           'CN'),
(12, '2026-08-19 09:10:30', 'alice', '192.168.1.100', 1, 'password', 'OpenSSH_9.0',           'CN'),
(13, '2026-08-19 14:00:00', 'charlie','10.0.0.50',    1, 'mfa',      'OpenSSH_9.0',           'CN'),
(14, '2026-08-20 02:30:00', 'admin', '23.94.250.18',  0, 'password', 'libssh2_1.10',          'US'),
(15, '2026-08-20 02:30:01', 'admin', '23.94.250.18',  0, 'password', 'libssh2_1.10',          'US'),
(16, '2026-08-20 02:30:02', 'admin', '23.94.250.18',  0, 'password', 'libssh2_1.10',          'US'),
(17, '2026-08-20 02:30:03', 'admin', '23.94.250.18',  0, 'password', 'libssh2_1.10',          'US'),
(18, '2026-08-20 02:30:04', 'admin', '23.94.250.18',  0, 'password', 'libssh2_1.10',          'US'),
(19, '2026-08-20 09:00:00', 'alice', '192.168.1.100', 1, 'ssh_key',  'OpenSSH_9.0',           'CN'),
(20, '2026-08-20 09:05:00', 'bob',   '192.168.1.101', 1, 'mfa',      'OpenSSH_9.0',           'CN');

-- 3. 网络流量 (DDoS 洪水 + C2 回连 + 正常业务)
INSERT INTO default.network_flows
(flow_time, src_ip, dst_ip, src_port, dst_port, protocol, bytes_sent, bytes_recv, packets, duration_ms, action) VALUES
('2026-08-19 08:20:15', '193.32.162.105', '192.168.1.10', 0,     80,   'TCP', 60,    0,    1, 5,    'blocked'),
('2026-08-19 08:20:16', '193.32.162.106', '192.168.1.10', 0,     80,   'TCP', 60,    0,    1, 5,    'blocked'),
('2026-08-19 08:20:17', '193.32.162.107', '192.168.1.10', 0,     80,   'TCP', 60,    0,    1, 5,    'blocked'),
('2026-08-19 08:20:18', '193.32.162.108', '192.168.1.10', 0,     80,   'TCP', 60,    0,    1, 5,    'blocked'),
('2026-08-19 08:20:19', '193.32.162.109', '192.168.1.10', 0,     80,   'TCP', 60,    0,    1, 5,    'blocked'),
('2026-08-19 03:05:00', '192.168.1.20',  '45.227.10.5',  49152, 8443, 'TCP', 256,   1024, 4, 50,   'allowed'),
('2026-08-19 03:05:30', '192.168.1.20',  '45.227.10.5',  49152, 8443, 'TCP', 256,   1024, 4, 50,   'allowed'),
('2026-08-19 03:06:00', '192.168.1.20',  '45.227.10.5',  49152, 8443, 'TCP', 256,   1024, 4, 50,   'allowed'),
('2026-08-19 23:55:00', '192.168.1.20',  '45.227.10.5',  49152, 8443, 'TCP', 256,   1024, 4, 50,   'allowed'),
('2026-08-20 02:05:00', '192.168.1.20',  '45.227.10.5',  49152, 8443, 'TCP', 256,   1024, 4, 50,   'allowed'),
('2026-08-19 09:00:00', '192.168.1.100', '192.168.1.10', 51000, 443,  'TCP', 512,   24576,30, 1200, 'allowed'),
('2026-08-19 09:01:00', '192.168.1.101', '192.168.1.10', 51001, 443,  'TCP', 512,   49152,40, 1500, 'allowed'),
('2026-08-19 09:02:00', '192.168.1.100', '192.168.1.10', 51002, 443,  'TCP', 256,   8192, 12,800,  'allowed'),
('2026-08-19 09:10:00', '192.168.1.30',  '8.8.8.8',      53000, 53,   'UDP', 64,    256,  2, 30,   'allowed'),
('2026-08-19 09:11:00', '192.168.1.30',  '1.1.1.1',      53001, 53,   'UDP', 64,    256,  2, 30,   'allowed'),
('2026-08-19 10:05:42', '185.220.101.47','192.168.1.10', 33210, 80,   'TCP', 1024,  0,    8, 100,  'blocked'),
('2026-08-19 10:05:43', '185.220.101.47','192.168.1.10', 33210, 80,   'TCP', 2048,  0,    12,100,  'blocked'),
('2026-08-19 12:00:00', '192.168.1.100', '192.168.1.20', 51010, 5432, 'TCP', 512,   8192, 10,900,  'allowed'),
('2026-08-19 12:01:00', '192.168.1.101', '192.168.1.20', 51011, 5432, 'TCP', 512,   16384,12,1000, 'allowed'),
('2026-08-20 09:15:00', '192.168.1.101', '45.227.10.5',  49200, 8443, 'TCP', 256,   512,  4, 60,   'blocked');

-- 4. IP 黑名单 / 威胁情报
INSERT INTO default.ip_blacklist
(ip, threat_type, risk_score, first_seen, last_seen, country, source) VALUES
('45.227.10.5',    'c2',         95, '2026-08-01 00:00:00', '2026-08-20 02:05:00', 'RU', 'feodo'),
('193.32.162.105', 'ddos_source', 88, '2026-08-10 00:00:00', '2026-08-19 08:20:19', 'NL', 'abuseipdb'),
('193.32.162.106', 'ddos_source', 88, '2026-08-10 00:00:00', '2026-08-19 08:20:19', 'NL', 'abuseipdb'),
('193.32.162.107', 'ddos_source', 87, '2026-08-10 00:00:00', '2026-08-19 08:20:19', 'NL', 'abuseipdb'),
('185.220.101.47', 'scanner',     72, '2026-08-05 00:00:00', '2026-08-19 10:05:43', 'DE', 'abuseipdb'),
('45.155.205.233', 'scanner',     65, '2026-08-08 00:00:00', '2026-08-19 11:00:00', 'US', 'abuseipdb'),
('23.94.250.18',   'botnet',      80, '2026-08-12 00:00:00', '2026-08-20 03:10:00', 'US', 'feodo'),
('185.234.219.10', 'phishing',    70, '2026-08-15 00:00:00', '2026-08-18 12:00:00', 'RO', 'local_siem'),
('91.218.12.11',   'c2',          90, '2026-07-20 00:00:00', '2026-08-18 20:00:00', 'RU', 'feodo'),
('103.97.176.25',  'scanner',     60, '2026-08-01 00:00:00', '2026-08-17 09:00:00', 'HK', 'abuseipdb'),
('194.169.175.10', 'ddos_source', 85, '2026-08-09 00:00:00', '2026-08-18 22:00:00', 'MD', 'abuseipdb'),
('5.188.206.14',   'botnet',      78, '2026-08-11 00:00:00', '2026-08-19 01:00:00', 'RU', 'feodo'),
('45.133.1.11',    'phishing',    68, '2026-08-14 00:00:00', '2026-08-18 15:00:00', 'RO', 'local_siem'),
('23.95.230.50',   'scanner',     58, '2026-08-03 00:00:00', '2026-08-16 11:00:00', 'US', 'abuseipdb'),
('193.34.169.20',  'c2',          92, '2026-07-25 00:00:00', '2026-08-18 23:00:00', 'RU', 'feodo');

-- 5. 防火墙日志 (拦截攻击 + 放行正常)
INSERT INTO default.firewall_logs
(log_time, action, direction, src_ip, dst_ip, src_port, dst_port, protocol, interface, rule_id) VALUES
('2026-08-19 02:14:05', 'deny', 'inbound',  '45.227.10.5',   '192.168.1.10', 51423, 22,    'TCP', 'eth0', 1001),
('2026-08-19 02:14:06', 'deny', 'inbound',  '45.227.10.5',   '192.168.1.10', 51423, 80,    'TCP', 'eth0', 1001),
('2026-08-19 02:14:07', 'deny', 'inbound',  '45.227.10.5',   '192.168.1.10', 51423, 3306,  'TCP', 'eth0', 1001),
('2026-08-19 02:14:08', 'deny', 'inbound',  '45.227.10.5',   '192.168.1.10', 51423, 6379,  'TCP', 'eth0', 1001),
('2026-08-19 02:46:10', 'deny', 'inbound',  '45.227.10.5',   '192.168.1.20', 51423, 5432,  'TCP', 'eth0', 1002),
('2026-08-19 08:20:15', 'deny', 'inbound',  '193.32.162.105','192.168.1.10', 0,     80,    'TCP', 'eth0', 2001),
('2026-08-19 08:20:16', 'deny', 'inbound',  '193.32.162.106','192.168.1.10', 0,     80,    'TCP', 'eth0', 2001),
('2026-08-19 08:20:17', 'deny', 'inbound',  '193.32.162.107','192.168.1.10', 0,     80,    'TCP', 'eth0', 2001),
('2026-08-19 10:05:42', 'deny', 'inbound',  '185.220.101.47','192.168.1.10', 33210, 80,    'TCP', 'eth0', 2002),
('2026-08-19 10:05:43', 'deny', 'inbound',  '185.220.101.47','192.168.1.10', 33210, 80,    'TCP', 'eth0', 2002),
('2026-08-20 03:10:00', 'deny', 'inbound',  '23.94.250.18',  '192.168.1.30', 41022, 3389,  'TCP', 'eth0', 1003),
('2026-08-20 02:30:00', 'deny', 'inbound',  '23.94.250.18',  '192.168.1.10', 41022, 22,    'TCP', 'eth0', 1001),
('2026-08-20 09:15:00', 'deny', 'outbound', '192.168.1.101', '45.227.10.5',  49200, 8443,  'TCP', 'eth1', 3001),
('2026-08-19 09:00:00', 'allow','inbound',  '192.168.1.100', '192.168.1.10', 51000, 443,   'TCP', 'eth1', 4001),
('2026-08-19 09:01:00', 'allow','inbound',  '192.168.1.101', '192.168.1.10', 51001, 443,   'TCP', 'eth1', 4001),
('2026-08-19 09:10:00', 'allow','outbound', '192.168.1.30',  '8.8.8.8',       53000, 53,    'UDP', 'eth0', 4002),
('2026-08-19 09:11:00', 'allow','outbound', '192.168.1.30',  '1.1.1.1',       53001, 53,    'UDP', 'eth0', 4002),
('2026-08-19 12:00:00', 'allow','inbound',  '192.168.1.100', '192.168.1.20', 51010, 5432,  'TCP', 'eth1', 4003),
('2026-08-19 12:01:00', 'allow','inbound',  '192.168.1.101', '192.168.1.20', 51011, 5432,  'TCP', 'eth1', 4003);
