-- =====================================================================
-- NL2Chart 网络安全示例数据：nl2chart 库（MySQL）
-- 用途：网络安全监测与分析场景的演示/测试数据，覆盖登录认证、防火墙
--       访问控制、安全告警、威胁情报、资产漏洞、网络流量等分析域，
--       供 NL2Chart 演示与测试使用。
-- 日期使用 DATE_SUB(CURDATE() / NOW(), ...) 相对当前时间生成，保证
-- "近30天告警趋势" 等相对时间问题在任何时间执行都能命中数据。
--
-- 表清单：
--   设备资产域:    assets              安全资产表（含风险等级/暴露面）
--   漏洞管理域:    vulnerabilities     漏洞信息表（CVE + CVSS + 修复状态）
--   威胁情报域:    malicious_ips       恶意IP威胁情报表（来源/置信度/封禁）
--   认证审计域:    login_logs          登录日志表（含暴力破解攻击痕迹）
--   网络接入域:    firewall_logs       防火墙访问日志表（允许/拦截）
--   告警运营域:    security_alerts     安全告警表（类型/级别/处置状态）
--   流量分析域:    network_flows       网络流量小时统计表（入/出站、攻击包）
--
-- 导入方式（git bash）：
--   docker exec -i elastic_gates mysql -uroot -p123456 nl2chart < docs/sample/schema_security.sql
-- 或（本机 mysql 客户端）
--   mysql -uroot -p123456 -h 127.0.0.1 nl2chart < docs/sample/schema_security.sql
-- =====================================================================

SET NAMES utf8mb4;
SET autocommit = 1;

DROP TABLE IF EXISTS network_flows;
DROP TABLE IF EXISTS security_alerts;
DROP TABLE IF EXISTS firewall_logs;
DROP TABLE IF EXISTS login_logs;
DROP TABLE IF EXISTS malicious_ips;
DROP TABLE IF EXISTS vulnerabilities;
DROP TABLE IF EXISTS assets;

-- ---------------------------------------------------------------------
-- 安全资产表：描述被监控资产的类型、操作系统、安全区域、风险等级与公网暴露面
-- ---------------------------------------------------------------------
CREATE TABLE assets (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    asset_code  VARCHAR(32)     NOT NULL                COMMENT '资产编号',
    asset_name  VARCHAR(64)     NOT NULL                COMMENT '资产名称',
    asset_type  ENUM('server','database','app','firewall','switch','workstation') NOT NULL COMMENT '资产类型',
    os          VARCHAR(64)     NOT NULL DEFAULT ''     COMMENT '操作系统',
    ip          VARCHAR(45)     NOT NULL                COMMENT 'IP 地址',
    zone        ENUM('dmz','intranet','office') NOT NULL DEFAULT 'intranet' COMMENT '安全区域',
    owner       VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '责任人',
    dept        VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '所属部门',
    risk_level  ENUM('low','medium','high','critical') NOT NULL DEFAULT 'medium' COMMENT '风险评估等级',
    exposure    TINYINT         NOT NULL DEFAULT 0      COMMENT '公网暴露端口数',
    is_public   TINYINT(1)      NOT NULL DEFAULT 0      COMMENT '是否公网可达：1=是 0=否',
    created_at  DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '登记时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_asset_code (asset_code),
    UNIQUE KEY uk_ip (ip),
    KEY idx_type (asset_type),
    KEY idx_zone (zone),
    KEY idx_risk (risk_level)
) ENGINE = InnoDB COMMENT = '安全资产表';

INSERT INTO assets (asset_code, asset_name, asset_type, os, ip, zone, owner, dept, risk_level, exposure, is_public, created_at) VALUES
    ('AST-0001', '订单库',           'database',    'MySQL 5.7',               '10.10.1.10',  'intranet', '张伟', '运维部', 'critical',  0, 0, DATE_SUB(NOW(), INTERVAL 800 DAY)),
    ('AST-0002', '账务库',           'database',    'MySQL 8.0',               '10.10.1.11',  'intranet', '张伟', '运维部', 'critical',  0, 0, DATE_SUB(NOW(), INTERVAL 760 DAY)),
    ('AST-0003', 'BI 分析平台',      'database',    'ClickHouse 24.3',         '10.10.1.20',  'intranet', '王强', '研发部', 'high',      0, 0, DATE_SUB(NOW(), INTERVAL 500 DAY)),
    ('AST-0004', 'Web 前端网关',     'app',         'Nginx 1.24',              '10.10.1.30',  'dmz',     '刘敏', '运维部', 'high',      2, 1, DATE_SUB(NOW(), INTERVAL 900 DAY)),
    ('AST-0005', 'API 网关',         'app',         'Nginx 1.24',              '10.10.1.31',  'dmz',     '刘敏', '运维部', 'high',      2, 1, DATE_SUB(NOW(), INTERVAL 850 DAY)),
    ('AST-0006', '订单服务',         'app',         'CentOS 7.9 / Java 8',     '10.10.1.40',  'intranet', '陈磊', '研发部', 'high',      0, 0, DATE_SUB(NOW(), INTERVAL 700 DAY)),
    ('AST-0007', '文件服务',         'app',         'Ubuntu 22.04 / Java 11',  '10.10.1.50',  'intranet', '陈磊', '研发部', 'medium',    0, 0, DATE_SUB(NOW(), INTERVAL 620 DAY)),
    ('AST-0008', '堡垒机',           'server',      'CentOS 7.9 / JumpServe',  '10.10.1.60',  'dmz',     '杨军', '安全部', 'high',      1, 1, DATE_SUB(NOW(), INTERVAL 950 DAY)),
    ('AST-0009', 'OA 办公系统',      'app',         'Windows Server 2019',     '10.10.1.70',  'dmz',     '赵静', '人事部', 'high',      1, 1, DATE_SUB(NOW(), INTERVAL 600 DAY)),
    ('AST-0010', 'VPN 网关',         'firewall',    'OpenVPN 2.5',             '10.10.1.80',  'dmz',     '杨军', '安全部', 'high',      1, 1, DATE_SUB(NOW(), INTERVAL 1000 DAY)),
    ('AST-0011', '核心交换机',       'switch',      'Huawei CE6850',           '10.10.1.90',  'intranet', '孙鹏', '运维部', 'low',       0, 0, DATE_SUB(NOW(), INTERVAL 1100 DAY)),
    ('AST-0012', '监控中心',         'server',      'Ubuntu 22.04 / Zabbix',   '10.10.1.100', 'intranet', '孙鹏', '运维部', 'medium',    0, 0, DATE_SUB(NOW(), INTERVAL 550 DAY)),
    ('AST-0013', 'AD 域控',          'server',      'Windows Server 2019',     '10.10.1.101', 'intranet', '杨军', '安全部', 'critical',  0, 0, DATE_SUB(NOW(), INTERVAL 950 DAY));

-- ---------------------------------------------------------------------
-- 漏洞信息表：CVE 编号、CVSS 评分、受影响资产、发现/修复时间与修复时效
-- ---------------------------------------------------------------------
CREATE TABLE vulnerabilities (
    id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    asset_ip       VARCHAR(45)     NOT NULL                COMMENT '受影响资产 IP',
    cve_id         VARCHAR(32)     NOT NULL                COMMENT 'CVE 编号',
    vuln_name      VARCHAR(128)    NOT NULL                COMMENT '漏洞名称',
    severity       ENUM('critical','high','medium','low') NOT NULL COMMENT '严重级别',
    cvss_score     DECIMAL(3,1)    NOT NULL DEFAULT 0.0    COMMENT 'CVSS 评分（0-10）',
    vuln_type      VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '漏洞类型（Web/操作系统/中间件/数据库/配置）',
    discovered_at  DATE            NOT NULL                COMMENT '发现日期',
    patched_at     DATE            NULL                    COMMENT '修复日期，NULL 表示未修复',
    status         ENUM('open','processing','fixed','accepted') NOT NULL DEFAULT 'open' COMMENT '修复状态：未修复/修复中/已修复/已接受风险',
    days_to_fix    INT             NULL                    COMMENT '修复耗时（天），未修复为 NULL',
    PRIMARY KEY (id),
    KEY idx_asset (asset_ip),
    KEY idx_severity (severity),
    KEY idx_status (status),
    KEY idx_cve (cve_id)
) ENGINE = InnoDB COMMENT = '漏洞信息表';

INSERT INTO vulnerabilities (asset_ip, cve_id, vuln_name, severity, cvss_score, vuln_type, discovered_at, patched_at, status, days_to_fix) VALUES
    ('10.10.1.40',  'CVE-2021-44228', 'Apache Log4j2 远程代码执行 (Log4Shell)',               'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 120 DAY), DATE_SUB(CURDATE(), INTERVAL 114 DAY), 'fixed',     6),
    ('10.10.1.70',  'CVE-2017-5638',  'Apache Struts2 Jakarta 插件 RCE',                       'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 200 DAY), DATE_SUB(CURDATE(), INTERVAL 191 DAY), 'fixed',     9),
    ('10.10.1.30',  'CVE-2023-25157', 'GeoServer OGC 过滤 SQL 注入',                           'high',      9.8, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 45 DAY),  NULL,                                        'processing', NULL),
    ('10.10.1.101', 'CVE-2020-1472',  'Zerologon 域控制器权限提升',                             'critical', 10.0, '操作系统', DATE_SUB(CURDATE(), INTERVAL 30 DAY),  NULL,                                        'open',      NULL),
    ('10.10.1.11',  'CVE-2022-22965', 'Spring Framework RCE (Spring4Shell)',                   'critical',  9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 400 DAY), DATE_SUB(CURDATE(), INTERVAL 386 DAY), 'fixed',    14),
    ('10.10.1.31',  'CVE-2019-19781', 'Citrix ADC 目录穿越 RCE',                               'critical',  9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 300 DAY), DATE_SUB(CURDATE(), INTERVAL 279 DAY), 'fixed',    21),
    ('10.10.1.80',  'CVE-2020-17518', 'Apache Flink 目录穿越 RCE',                             'high',      9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 25 DAY),  NULL,                                        'processing', NULL),
    ('10.10.1.50',  'CVE-2023-33246', 'Apache RocketMQ RCE',                                   'high',      9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 18 DAY),  NULL,                                        'open',      NULL),
    ('10.10.1.40',  'CVE-2021-45046', 'Apache Log4j2 二次拒绝服务升级漏洞',                     'high',      9.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 100 DAY), DATE_SUB(CURDATE(), INTERVAL 82 DAY),  'fixed',    18),
    ('10.10.1.70',  'CVE-2021-44228', 'OA 系统 Log4j 远程代码执行 (Log4Shell)',                'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 90 DAY),  DATE_SUB(CURDATE(), INTERVAL 79 DAY),  'fixed',    11),
    ('10.10.1.30',  'CVE-2019-11043', 'PHP-FPM 远程代码执行',                                   'high',      9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 150 DAY), DATE_SUB(CURDATE(), INTERVAL 150 DAY), 'accepted', NULL),
    ('10.10.1.31',  'CVE-2018-11776', 'Apache Struts2 OGNL RCE',                                'critical',  9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 60 DAY),  NULL,                                        'open',      NULL),
    ('10.10.1.10',  'CVE-2016-6662',  'MySQL 提权漏洞',                                        'high',      7.6, '数据库', DATE_SUB(CURDATE(), INTERVAL 500 DAY), DATE_SUB(CURDATE(), INTERVAL 468 DAY), 'fixed',    32),
    ('10.10.1.11',  'CVE-2022-0847',  'Dirty Pipe 本地权限提升',                                'high',      8.8, '操作系统', DATE_SUB(CURDATE(), INTERVAL 220 DAY), DATE_SUB(CURDATE(), INTERVAL 215 DAY), 'fixed',     5),
    ('10.10.1.20',  'CVE-2021-3156',  'sudo 堆缓冲区溢出提权 (Baron Samedit)',                  'high',      7.8, '操作系统', DATE_SUB(CURDATE(), INTERVAL 260 DAY), DATE_SUB(CURDATE(), INTERVAL 252 DAY), 'fixed',     8),
    ('10.10.1.101', 'CVE-2021-1675',  'PrintNightmare 远程代码执行',                            'critical',  8.8, '操作系统', DATE_SUB(CURDATE(), INTERVAL 350 DAY), DATE_SUB(CURDATE(), INTERVAL 337 DAY), 'fixed',    13),
    ('10.10.1.50',  'CVE-2021-40444', 'MSHTML 远程代码执行',                                   'high',      7.8, '操作系统', DATE_SUB(CURDATE(), INTERVAL 220 DAY), DATE_SUB(CURDATE(), INTERVAL 202 DAY), 'fixed',    18),
    ('10.10.1.60',  'CVE-2021-22955', 'Citrix ADC 信息泄露',                                   'medium',    5.5, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 480 DAY), DATE_SUB(CURDATE(), INTERVAL 449 DAY), 'fixed',    31),
    ('10.10.1.30',  'CVE-2024-6387',  'OpenSSH regreSSHion 远程代码执行',                       'critical',  8.1, '操作系统', DATE_SUB(CURDATE(), INTERVAL 15 DAY),  NULL,                                        'processing', NULL),
    ('10.10.1.80',  'CVE-2024-3094',  'xz-utils 供应链后门',                                   'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 10 DAY),   NULL,                                        'processing', NULL),
    ('10.10.1.40',  'CVE-2023-46604', 'Apache ActiveMQ 反序列化 RCE',                           'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 8 DAY),    NULL,                                        'open',      NULL),
    ('10.10.1.70',  'CVE-2023-34362', 'MOVEit Transfer SQL 注入',                              'critical',  9.8, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 70 DAY),  DATE_SUB(CURDATE(), INTERVAL 56 DAY),  'fixed',    14),
    ('10.10.1.31',  'CVE-2022-26134', 'Atlassian Confluence OGNL 注入 RCE',                    'critical',  9.8, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 130 DAY), DATE_SUB(CURDATE(), INTERVAL 117 DAY), 'fixed',    13),
    ('10.10.1.10',  'CVE-2023-21839', 'Oracle WebLogic 反序列化 RCE',                          'high',     7.5, '中间件', DATE_SUB(CURDATE(), INTERVAL 55 DAY),  DATE_SUB(CURDATE(), INTERVAL 40 DAY),  'fixed',    15),
    ('10.10.1.100', 'CVE-2023-22527', 'Atlassian Confluence SSTI RCE',                         'critical', 10.0, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 20 DAY),  NULL,                                        'open',      NULL),
    ('10.10.1.20',  'CVE-2023-46604', 'ActiveMQ OpenWire 协议反序列化执行',                    'critical', 10.0, '中间件', DATE_SUB(CURDATE(), INTERVAL 12 DAY),   NULL,                                        'processing', NULL),
    ('10.10.1.60',  'CVE-2022-40684', 'Fortinet 设备认证绕过',                                 'critical',  9.6, '防火墙', DATE_SUB(CURDATE(), INTERVAL 240 DAY), DATE_SUB(CURDATE(), INTERVAL 231 DAY), 'fixed',     9),
    ('10.10.1.80',  'CVE-2023-27997', 'Fortinet SSL-VPN 堆溢出 RCE',                           'critical', 10.0, '防火墙', DATE_SUB(CURDATE(), INTERVAL 80 DAY),  DATE_SUB(CURDATE(), INTERVAL 71 DAY),  'fixed',     9),
    ('10.10.1.90',  'CVE-2021-27065', 'Exchange Server 任意文件写入',                          'high',      7.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 320 DAY), DATE_SUB(CURDATE(), INTERVAL 296 DAY), 'fixed',    24),
    ('10.10.1.101', 'CVE-2024-3400',  'Palo Alto PAN-OS 命令注入',                             'critical', 10.0, '防火墙', DATE_SUB(CURDATE(), INTERVAL 6 DAY),    NULL,                                        'open',      NULL),
    ('10.10.1.90',  'CVE-2021-26084', 'Confluence 服务器 OGNL 注入',                           'high',      9.8, 'Web应用', DATE_SUB(CURDATE(), INTERVAL 360 DAY), DATE_SUB(CURDATE(), INTERVAL 347 DAY), 'fixed',    13),
    ('10.10.1.100', 'CVE-2022-1388',  'F5 BIG-IP iControl REST 认证绕过',                      'critical',  9.8, '中间件', DATE_SUB(CURDATE(), INTERVAL 110 DAY), DATE_SUB(CURDATE(), INTERVAL 99 DAY),  'fixed',    11);

-- ---------------------------------------------------------------------
-- 恶意IP威胁情报表：威胁类型、来源国家、置信度、攻击次数与封禁状态
-- ---------------------------------------------------------------------
CREATE TABLE malicious_ips (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    ip           VARCHAR(45)     NOT NULL                COMMENT '恶意IP',
    threat_type  ENUM('Port_Scan','Brute_Force','C2_Connection','DDoS','Cryptomining','Phishing','Botnet','Malware_Distribution') NOT NULL COMMENT '威胁类型',
    country      VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '来源国家/地区',
    confidence   TINYINT         NOT NULL DEFAULT 0      COMMENT '置信度（0-100）',
    first_seen   DATE            NOT NULL                COMMENT '首次发现日期',
    last_seen    DATE            NOT NULL                COMMENT '最近发现日期',
    attack_count INT             NOT NULL DEFAULT 0      COMMENT '关联攻击次数',
    block_status ENUM('blocked','monitoring','released') NOT NULL DEFAULT 'monitoring' COMMENT '封禁状态：已封禁/观察/已解封',
    PRIMARY KEY (id),
    UNIQUE KEY uk_ip (ip),
    KEY idx_threat (threat_type),
    KEY idx_country (country),
    KEY idx_status (block_status)
) ENGINE = InnoDB COMMENT = '恶意IP威胁情报表';

INSERT INTO malicious_ips (ip, threat_type, country, confidence, first_seen, last_seen, attack_count, block_status) VALUES
    ('203.0.113.10',  'Brute_Force',        '俄罗斯',   92, DATE_SUB(CURDATE(), INTERVAL 180 DAY), DATE_SUB(CURDATE(), INTERVAL 2 DAY),  1560, 'blocked'),
    ('198.51.100.23', 'Port_Scan',          '美国',     88, DATE_SUB(CURDATE(), INTERVAL 300 DAY), DATE_SUB(CURDATE(), INTERVAL 1 DAY),  3420, 'blocked'),
    ('185.220.101.34','C2_Connection',      '荷兰',     96, DATE_SUB(CURDATE(), INTERVAL 150 DAY), DATE_SUB(CURDATE(), INTERVAL 5 DAY),   420, 'blocked'),
    ('103.75.190.50', 'DDoS',               '新加坡',   85, DATE_SUB(CURDATE(), INTERVAL 200 DAY), DATE_SUB(CURDATE(), INTERVAL 3 DAY),   880, 'blocked'),
    ('45.155.205.1',  'Phishing',           '俄罗斯',   90, DATE_SUB(CURDATE(), INTERVAL 120 DAY), DATE_SUB(CURDATE(), INTERVAL 4 DAY),   310, 'blocked'),
    ('91.219.237.101','Cryptomining',       '乌克兰',   89, DATE_SUB(CURDATE(), INTERVAL 90 DAY),  DATE_SUB(CURDATE(), INTERVAL 6 DAY),   260, 'blocked'),
    ('104.244.73.159','Botnet',             '美国',     87, DATE_SUB(CURDATE(), INTERVAL 220 DAY), DATE_SUB(CURDATE(), INTERVAL 8 DAY),  1200, 'blocked'),
    ('31.13.124.200', 'Malware_Distribution','伊朗',   82, DATE_SUB(CURDATE(), INTERVAL 60 DAY),  DATE_SUB(CURDATE(), INTERVAL 9 DAY),   190, 'blocked'),
    ('202.96.134.33', 'Port_Scan',          '中国',     75, DATE_SUB(CURDATE(), INTERVAL 350 DAY), DATE_SUB(CURDATE(), INTERVAL 10 DAY), 2100, 'blocked'),
    ('197.248.5.12',  'Brute_Force',        '尼日利亚', 70, DATE_SUB(CURDATE(), INTERVAL 150 DAY), DATE_SUB(CURDATE(), INTERVAL 15 DAY),  620, 'monitoring'),
    ('203.0.113.77',  'C2_Connection',      '美国',     80, DATE_SUB(CURDATE(), INTERVAL 100 DAY), DATE_SUB(CURDATE(), INTERVAL 12 DAY),  95,  'blocked'),
    ('198.51.100.88', 'DDoS',               '韩国',     72, DATE_SUB(CURDATE(), INTERVAL 130 DAY), DATE_SUB(CURDATE(), INTERVAL 20 DAY),  450, 'monitoring'),
    ('176.9.23.41',   'Brute_Force',        '德国',     68, DATE_SUB(CURDATE(), INTERVAL 400 DAY), DATE_SUB(CURDATE(), INTERVAL 30 DAY), 1800, 'released'),
    ('159.65.12.7',   'Port_Scan',          '美国',     65, DATE_SUB(CURDATE(), INTERVAL 380 DAY), DATE_SUB(CURDATE(), INTERVAL 25 DAY), 2400, 'released'),
    ('185.243.16.90', 'Cryptomining',       '荷兰',     78, DATE_SUB(CURDATE(), INTERVAL 85 DAY),  DATE_SUB(CURDATE(), INTERVAL 7 DAY),   180, 'blocked'),
    ('45.227.254.1',  'Phishing',           '俄罗斯',   84, DATE_SUB(CURDATE(), INTERVAL 70 DAY),  DATE_SUB(CURDATE(), INTERVAL 11 DAY),  130, 'blocked'),
    ('103.86.98.5',   'Botnet',             '越南',     76, DATE_SUB(CURDATE(), INTERVAL 160 DAY), DATE_SUB(CURDATE(), INTERVAL 18 DAY),  720, 'monitoring'),
    ('154.16.192.30', 'Malware_Distribution','美国',    74, DATE_SUB(CURDATE(), INTERVAL 140 DAY), DATE_SUB(CURDATE(), INTERVAL 22 DAY),  260, 'monitoring'),
    ('87.236.16.10',  'Phishing',           '罗马尼亚', 79, DATE_SUB(CURDATE(), INTERVAL 95 DAY),  DATE_SUB(CURDATE(), INTERVAL 13 DAY),  85,  'blocked'),
    ('141.98.80.7',   'Brute_Force',        '保加利亚', 73, DATE_SUB(CURDATE(), INTERVAL 175 DAY), DATE_SUB(CURDATE(), INTERVAL 28 DAY),  950, 'monitoring');

-- ---------------------------------------------------------------------
-- 登录日志表：认证审计数据，含客户端方式、认证方法、成败结果与失败原因
-- ---------------------------------------------------------------------
CREATE TABLE login_logs (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    log_time    DATETIME        NOT NULL                COMMENT '登录时间',
    username    VARCHAR(32)     NOT NULL                COMMENT '登录用户名',
    src_ip      VARCHAR(45)     NOT NULL                COMMENT '来源 IP',
    client      VARCHAR(16)     NOT NULL DEFAULT ''     COMMENT '客户端类型（SSH/RDP/VPN/Web/API）',
    auth_method VARCHAR(16)     NOT NULL DEFAULT ''     COMMENT '认证方式（password/OTP/certificate）',
    result      ENUM('success','failed') NOT NULL       COMMENT '登录结果',
    fail_reason VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '失败原因，成功为空',
    dept        VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '用户所属部门',
    PRIMARY KEY (id),
    KEY idx_time (log_time),
    KEY idx_username (username),
    KEY idx_src_ip (src_ip),
    KEY idx_result (result)
) ENGINE = InnoDB COMMENT = '登录日志表';

-- ---------------------------------------------------------------------
-- 防火墙访问日志表：源/目的 IP 与端口、协议、放行/拦截动作与规则
-- ---------------------------------------------------------------------
CREATE TABLE firewall_logs (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    log_time    DATETIME        NOT NULL                COMMENT '访问时间',
    src_ip      VARCHAR(45)     NOT NULL                COMMENT '源 IP',
    dst_ip      VARCHAR(45)     NOT NULL                COMMENT '目的 IP',
    src_port    INT             NOT NULL DEFAULT 0      COMMENT '源端口',
    dst_port    VARCHAR(8)      NOT NULL DEFAULT ''     COMMENT '目的端口',
    protocol    VARCHAR(8)      NOT NULL DEFAULT ''     COMMENT '协议（tcp/udp/icmp）',
    rule_action ENUM('allow','deny') NOT NULL           COMMENT '动作：放行/拦截',
    rule_name   VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '命中的策略规则',
    direction   ENUM('in','out','internal') NOT NULL    COMMENT '方向：入站/出站/内网',
    bytes       BIGINT          NOT NULL DEFAULT 0      COMMENT '传输字节数',
    PRIMARY KEY (id),
    KEY idx_time (log_time),
    KEY idx_src_ip (src_ip),
    KEY idx_dst_ip (dst_ip),
    KEY idx_action (rule_action),
    KEY idx_dst_port (dst_port)
) ENGINE = InnoDB COMMENT = '防火墙访问日志表';

-- ---------------------------------------------------------------------
-- 安全告警表：告警类型、严重级别、源/目的信息、处置状态与响应时长
-- ---------------------------------------------------------------------
CREATE TABLE security_alerts (
    id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    alert_time       DATETIME        NOT NULL                COMMENT '告警时间',
    alert_type       VARCHAR(32)     NOT NULL                COMMENT '告警类型（攻击类型）',
    severity         ENUM('critical','high','medium','low') NOT NULL COMMENT '严重级别',
    src_ip           VARCHAR(45)     NOT NULL DEFAULT ''     COMMENT '攻击源 IP',
    dst_ip           VARCHAR(45)     NOT NULL DEFAULT ''     COMMENT '攻击目标 IP',
    dst_port         VARCHAR(8)      NOT NULL DEFAULT ''     COMMENT '攻击目标端口',
    event_count      INT             NOT NULL DEFAULT 1      COMMENT '关联事件数',
    status           ENUM('closed','processing','open','false_positive') NOT NULL DEFAULT 'open' COMMENT '处置状态',
    assignee         VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '处置人，未分派为空',
    response_minutes INT             NULL                    COMMENT '响应耗时（分钟），未关闭为 NULL',
    PRIMARY KEY (id),
    KEY idx_time (alert_time),
    KEY idx_type (alert_type),
    KEY idx_severity (severity),
    KEY idx_src_ip (src_ip),
    KEY idx_status (status)
) ENGINE = InnoDB COMMENT = '安全告警表';

-- ---------------------------------------------------------------------
-- 网络流量小时统计表：入/出站带宽、总包数、攻击包数与攻击类型
-- ---------------------------------------------------------------------
CREATE TABLE network_flows (
    id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    stat_hour      DATETIME        NOT NULL                COMMENT '统计小时',
    direction      ENUM('IN','OUT') NOT NULL               COMMENT '方向：入站/出站',
    bandwidth_mbps DECIMAL(10,1)   NOT NULL DEFAULT 0      COMMENT '带宽（Mbps）',
    total_packets  BIGINT          NOT NULL DEFAULT 0      COMMENT '总包数',
    attack_packets BIGINT          NOT NULL DEFAULT 0      COMMENT '攻击包数（疑似）',
    attack_type    VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '攻击类型，无攻击为空',
    PRIMARY KEY (id),
    KEY idx_hour (stat_hour),
    KEY idx_direction (direction)
) ENGINE = InnoDB COMMENT = '网络流量小时统计表';

-- =====================================================================
-- 批量数据生成：使用存储过程生成可分析的日志/告警/流量数据
-- 分布设计：
--   login_logs      近 30 天约 6000 条；约 10% 为恶意源 IP 的失败尝试，
--                   模拟暴力破解攻击（崩溃式密码猜测 + 少量成功后失守）
--   firewall_logs   近 60 天约 12000 条；80% 业务放行，20% 拦截（来自
--                   恶意 IP 对高危端口的访问）
--   security_alerts 近 90 天约 1000 条；覆盖 10 种攻击类型与 4 级告警，
--                   处置状态含未处理/处理中/已关闭/误报
--   network_flows   近 30 天按小时统计入/出站流量，凌晨时段注入攻击包
--                   尖峰，白天流量高于夜间
-- =====================================================================
DROP PROCEDURE IF EXISTS sp_gen_security_data;
DELIMITER $$
CREATE PROCEDURE sp_gen_security_data()
BEGIN
  DECLARE i INT DEFAULT 0;
  DECLARE v_days INT DEFAULT 0;
  DECLARE v_h INT DEFAULT 0;
  DECLARE v_t DATETIME;
  DECLARE v_u VARCHAR(32);
  DECLARE v_d VARCHAR(32);
  DECLARE v_sip VARCHAR(45);
  DECLARE v_dip VARCHAR(45);
  DECLARE v_res VARCHAR(16);
  DECLARE v_fr VARCHAR(32);
  DECLARE v_sev VARCHAR(16);
  DECLARE v_atype VARCHAR(32);
  DECLARE v_st VARCHAR(16);
  DECLARE v_act VARCHAR(8);
  DECLARE v_dir VARCHAR(8);
  DECLARE v_base DECIMAL(10,1);
  DECLARE v_pk INT DEFAULT 0;
  DECLARE v_rn INT DEFAULT 0;
  DECLARE v_p1 VARCHAR(8) DEFAULT '';
  DECLARE v_att INT DEFAULT 0;

  DROP TEMPORARY TABLE IF EXISTS tmp_users;
  CREATE TEMPORARY TABLE tmp_users (username VARCHAR(32), dept VARCHAR(32));
  INSERT INTO tmp_users VALUES
    ('zhangsan','研发部'), ('lisi','研发部'), ('wangwu','研发部'),
    ('zhaoliu','运维部'), ('sunqi','运维部'), ('zhouba','运维部'),
    ('wujiu','安全部'), ('zhengshi','安全部'), ('chen01','财务部'),
    ('yang02','人事部'), ('ops_monitor','运维部'), ('backup_svc','运维部'),
    ('dba01','研发部'), ('dev02','研发部'), ('test01','测试部');

  -- 1) 补充安全资产（手工 13 台之外的批量资产，IP 段 10.20.x.x 避免与手工数据冲突）
  SET autocommit = 0;
  SET i = 0;
  WHILE i < 50 DO
    SET v_days = FLOOR(RAND()*720);
    INSERT INTO assets (asset_code, asset_name, asset_type, os, ip, zone, owner, dept, risk_level, exposure, is_public, created_at)
    VALUES (
      CONCAT('AST-', LPAD(14+i, 4, '0')),
      CONCAT('svc-', ELT(1+MOD(i,6),'web','api','cache','mq','log','etl'), '-', LPAD(1+MOD(i*7,90), 2, '0')),
      ELT(1+MOD(i,7),'server','server','app','app','database','switch','workstation'),
      ELT(1+MOD(i,4),'CentOS 7.9','Ubuntu 22.04','Windows Server 2019','Debian 11'),
      CONCAT('10.20.', MOD(i,4), '.', 10+MOD(i*7,220)),
      ELT(1+MOD(i,3),'intranet','intranet','office'),
      ELT(1+MOD(i,8),'李伟','王强','张华','刘敏','陈磊','杨军','赵静','孙鹏'),
      ELT(1+MOD(i,5),'研发部','运维部','安全部','财务部','人事部'),
      ELT(1+MOD(i,4),'low','medium','high','medium'),
      MOD(i,3),
      MOD(i,5) = 0,
      DATE_SUB(NOW(), INTERVAL v_days DAY)
    );
    SET i = i + 1;
    IF MOD(i, 200) = 0 THEN COMMIT; END IF;
  END WHILE;

  -- 2) 补充恶意 IP 情报表（除手工 20 条外再生成 360 条随机威胁情报）
  SET i = 0;
  WHILE i < 360 DO
    SET v_sip = CONCAT(1+MOD(i,64), '.', 110+MOD(i*3,40), '.', 200+MOD(i*7,50), '.', 1+MOD(i*11,250));
    INSERT INTO malicious_ips (ip, threat_type, country, confidence, first_seen, last_seen, attack_count, block_status)
    VALUES (
      v_sip,
      ELT(1+MOD(i,8),'Port_Scan','Brute_Force','C2_Connection','DDoS','Cryptomining','Phishing','Botnet','Malware_Distribution'),
      ELT(1+MOD(i,12),'俄罗斯','美国','韩国','巴西','荷兰','乌克兰','伊朗','印度尼西亚','德国','法国','越南','尼日利亚'),
      FLOOR(50+RAND()*50),
      DATE_SUB(CURDATE(), INTERVAL 20+FLOOR(RAND()*200) DAY),
      DATE_SUB(CURDATE(), INTERVAL FLOOR(RAND()*30) DAY),
      FLOOR(RAND()*2000),
      ELT(1+MOD(i,4),'blocked','blocked','monitoring','released')
    );
    SET i = i + 1;
    IF MOD(i, 200) = 0 THEN COMMIT; END IF;
  END WHILE;

  -- 3) 登录日志：近 30 天约 6000 条，10% 恶意尝试（暴力破解）
  --    恶意尝试中约 70% 集中于少数主要攻击者 IP（模拟定向暴力破解），
  --    其余 30% 随机来自已封禁 IP（模拟扫描后的大规模分布式爆破）
  SET i = 0;
  WHILE i < 6000 DO
    SET v_days = FLOOR(RAND()*30);
    IF RAND() < 0.85 THEN
      SET v_h = 8 + FLOOR(RAND()*13);
    ELSE
      SET v_h = FLOOR(RAND()*8);
    END IF;
    SET v_t = TIMESTAMP(DATE_SUB(CURDATE(), INTERVAL v_days DAY), MAKETIME(v_h, FLOOR(RAND()*60), FLOOR(RAND()*60)));

    IF RAND() < 0.10 THEN
      IF RAND() < 0.70 THEN
        SET v_sip = ELT(1+MOD(i,3),'203.0.113.10','141.98.80.7','103.75.190.50');
        SET v_u = ELT(1+MOD(i,3),'admin','root','administrator');
        SET v_res = IF(RAND() < 0.90, 'failed', 'success');
        SET v_fr = IF(v_res = 'failed', ELT(1+MOD(i,3),'密码错误','密码错误','账号锁定'), '');
        SET v_d = '';
        INSERT INTO login_logs (log_time, username, src_ip, client, auth_method, result, fail_reason, dept)
        VALUES (v_t, v_u, v_sip, 'SSH', 'password', v_res, v_fr, v_d);
      ELSE
        SELECT ip INTO v_sip FROM malicious_ips WHERE block_status = 'blocked' ORDER BY RAND() LIMIT 1;
        SET v_u = ELT(1+MOD(i,4),'admin','root','administrator','test');
        SET v_res = IF(RAND() < 0.85, 'failed', 'success');
        SET v_fr = IF(v_res = 'failed', ELT(1+MOD(i,5),'密码错误','密码错误','账号不存在','密码错误','账号锁定'), '');
        SET v_d = '';
        INSERT INTO login_logs (log_time, username, src_ip, client, auth_method, result, fail_reason, dept)
        VALUES (v_t, v_u, v_sip, ELT(1+MOD(i,4),'SSH','SSH','RDP','SSH'), 'password', v_res, v_fr, v_d);
      END IF;
    ELSE
      SELECT username, dept INTO v_u, v_d FROM tmp_users ORDER BY RAND() LIMIT 1;
      IF RAND() < 0.12 THEN
        SET v_sip = CONCAT('202.105.', FLOOR(RAND()*50), '.', 2+FLOOR(RAND()*250));
        SET v_dir = 'VPN';
      ELSE
        SET v_sip = CONCAT('10.10.', 1+FLOOR(RAND()*2), '.', 30+FLOOR(RAND()*200));
        SET v_dir = 'LAN';
      END IF;
      SET v_res = IF(RAND() < 0.93, 'success', 'failed');
      SET v_fr = IF(v_res = 'success', '', ELT(1+MOD(i,4),'密码错误','令牌过期','密码错误','密码过期'));
      INSERT INTO login_logs (log_time, username, src_ip, client, auth_method, result, fail_reason, dept)
      VALUES (v_t, v_u, v_sip, ELT(1+MOD(i,5),'SSH','Web','VPN','RDP','API'), ELT(1+MOD(i,4),'password','password','OTP','certificate'), v_res, v_fr, v_d);
    END IF;
    SET i = i + 1;
    IF MOD(i, 500) = 0 THEN COMMIT; END IF;
  END WHILE;

  -- 4) 防火墙日志：近 60 天约 12000 条，20% 拦截
  SET i = 0;
  WHILE i < 12000 DO
    SET v_days = FLOOR(RAND()*60);
    IF RAND() < 0.70 THEN
      SET v_h = 8 + FLOOR(RAND()*12);
    ELSE
      SET v_h = FLOOR(RAND()*24);
    END IF;
    SET v_t = TIMESTAMP(DATE_SUB(CURDATE(), INTERVAL v_days DAY), MAKETIME(v_h, FLOOR(RAND()*60), FLOOR(RAND()*60)));

    IF RAND() < 0.20 THEN
      IF RAND() < 0.60 THEN
        SET v_sip = ELT(1+MOD(i,3),'203.0.113.10','198.51.100.23','104.244.73.159');
      ELSE
        SELECT ip INTO v_sip FROM malicious_ips WHERE block_status = 'blocked' ORDER BY RAND() LIMIT 1;
      END IF;
      SET v_dip = '10.10.1.30';
      SET v_dir = 'in';
      INSERT INTO firewall_logs (log_time, src_ip, dst_ip, src_port, dst_port, protocol, rule_action, rule_name, direction, bytes)
      VALUES (
        v_t, v_sip, v_dip, 1024+FLOOR(RAND()*64000),
        ELT(1+MOD(i,6),'22','3389','3306','6379','443','8080'),
        IF(RAND()<0.9,'tcp',IF(RAND()<0.5,'udp','icmp')),
        'deny',
        ELT(1+MOD(i,4),'IPS-Block','ACL-Deny','WAF-Block','IPS-Block'),
        v_dir, 40+FLOOR(RAND()*256)
      );
    ELSE
      SET v_act = IF(RAND() < 0.95, 'allow', 'deny');
      SET v_rn = FLOOR(RAND()*100);
      IF v_rn < 60 THEN
        SET v_dir = 'internal';
        SET v_sip = CONCAT('10.10.', 1+FLOOR(RAND()*2), '.', 50+FLOOR(RAND()*150));
        SET v_dip = CONCAT('10.10.1.', 10+FLOOR(RAND()*30));
        SET v_p1 = '22';
      ELSEIF v_rn < 85 THEN
        SET v_dir = 'in';
        SET v_sip = CONCAT('202.109.', FLOOR(RAND()*250), '.', 2+FLOOR(RAND()*250));
        SET v_dip = ELT(1+MOD(i,4),'10.10.1.30','10.10.1.31','10.10.1.70','10.10.1.80');
        SET v_p1 = IF(RAND()<0.6,'443','80');
      ELSE
        SET v_dir = 'out';
        SET v_sip = CONCAT('10.10.1.', 10+FLOOR(RAND()*30));
        SET v_dip = CONCAT('223.5.', FLOOR(RAND()*200), '.', 1+FLOOR(RAND()*250));
        SET v_p1 = IF(RAND()<0.5,'80','443');
      END IF;
      INSERT INTO firewall_logs (log_time, src_ip, dst_ip, src_port, dst_port, protocol, rule_action, rule_name, direction, bytes)
      VALUES (
        v_t, v_sip, v_dip, 1024+FLOOR(RAND()*64000), v_p1,
        IF(RAND()<0.9,'tcp','udp'),
        v_act,
        IF(v_act='allow','Biz-Allow','Data-Policy'),
        v_dir, 128+FLOOR(RAND()*60000)
      );
    END IF;
    SET i = i + 1;
    IF MOD(i, 1000) = 0 THEN COMMIT; END IF;
  END WHILE;

  -- 5) 安全告警：近 90 天约 1500 条，覆盖 10 种攻击类型
  SET i = 0;
  WHILE i < 1500 DO
    SET v_days = FLOOR(RAND()*90);
    SET v_h = FLOOR(RAND()*24);
    SET v_t = TIMESTAMP(DATE_SUB(CURDATE(), INTERVAL v_days DAY), MAKETIME(v_h, FLOOR(RAND()*60), FLOOR(RAND()*60)));
    SET v_atype = ELT(1+MOD(i,10),'Brute_Force','Port_Scan','SQL_Injection','XSS','Webshell','C2_Connection','Cryptomining','DDoS','Malware_Detected','Phishing_Attempt');

    IF RAND() < 0.05 THEN SET v_sev = 'critical';
      ELSEIF RAND() < 0.30 THEN SET v_sev = 'high';
      ELSEIF RAND() < 0.75 THEN SET v_sev = 'medium';
      ELSE SET v_sev = 'low';
    END IF;

    IF RAND() < 0.30 THEN
      SELECT ip INTO v_sip FROM malicious_ips ORDER BY RAND() LIMIT 1;
    ELSE
      SET v_sip = CONCAT('101.', FLOOR(RAND()*90), '.', FLOOR(RAND()*200), '.', 2+FLOOR(RAND()*250));
    END IF;
    SET v_dip = ELT(1+MOD(i,6),'10.10.1.30','10.10.1.31','10.10.1.70','10.10.1.80','10.10.1.40','10.10.1.60');

    IF RAND() < 0.55 THEN SET v_st = 'closed';
      ELSEIF RAND() < 0.75 THEN SET v_st = 'processing';
      ELSEIF RAND() < 0.90 THEN SET v_st = 'open';
      ELSE SET v_st = 'false_positive';
    END IF;

    INSERT INTO security_alerts (alert_time, alert_type, severity, src_ip, dst_ip, dst_port, event_count, status, assignee, response_minutes)
    VALUES (
      v_t, v_atype, v_sev, v_sip, v_dip,
      ELT(1+MOD(i,6),'443','80','443','3306','8080','22'),
      1+FLOOR(RAND()*500),
      v_st,
      IF(v_st = 'open', '', ELT(1+MOD(i,6),'张伟','李强','王斌','赵芳','刘洋','auto')),
      IF(v_st = 'closed', 5+FLOOR(RAND()*240), NULL)
    );
    SET i = i + 1;
    IF MOD(i, 500) = 0 THEN COMMIT; END IF;
  END WHILE;

  -- 6) 网络流量小时统计：近 30 天，入/出站各 1 行/小时，凌晨注入攻击包尖峰
  SET i = 0;
  WHILE i < 30*24*2 DO
    SET v_days = FLOOR(i / 48);
    SET v_h = MOD(FLOOR(i/2), 24);
    SET v_dir = ELT(1+MOD(i,2),'IN','OUT');
    SET v_t = TIMESTAMP(DATE_SUB(CURDATE(), INTERVAL v_days DAY), MAKETIME(v_h, 0, 0));
    IF v_h >= 9 AND v_h < 22 THEN
      SET v_base = 300 + RAND()*500;
    ELSE
      SET v_base = 60 + RAND()*150;
    END IF;
    IF v_dir = 'IN' THEN SET v_base = v_base * 1.4; END IF;
    SET v_pk = FLOOR(v_base * (400+RAND()*400));
    SET v_att = IF(v_h >= 1 AND v_h <= 5, FLOOR(v_pk * 0.15), IF(RAND()<0.97, 0, FLOOR(v_pk * 0.05)));
    IF RAND() < 0.6 THEN SET v_att = 0; END IF;
    INSERT INTO network_flows (stat_hour, direction, bandwidth_mbps, total_packets, attack_packets, attack_type)
    VALUES (v_t, v_dir, ROUND(v_base,1), v_pk, v_att,
            IF(v_att = 0, '', ELT(1+MOD(i,5),'Port_Scan','C2_Connection','Brute_Force','Cryptomining','Malware_Detected')));
    SET i = i + 1;
    IF MOD(i, 1000) = 0 THEN COMMIT; END IF;
  END WHILE;

  COMMIT;
  SET autocommit = 1;
  DROP TEMPORARY TABLE IF EXISTS tmp_users;
END$$
DELIMITER ;

CALL sp_gen_security_data();
DROP PROCEDURE IF EXISTS sp_gen_security_data;

-- =====================================================================
-- 数据完成情况自检
-- =====================================================================
SELECT 'assets' AS tbl, COUNT(*) AS rows_cnt FROM assets
UNION ALL SELECT 'vulnerabilities', COUNT(*) FROM vulnerabilities
UNION ALL SELECT 'malicious_ips', COUNT(*) FROM malicious_ips
UNION ALL SELECT 'login_logs', COUNT(*) FROM login_logs
UNION ALL SELECT 'firewall_logs', COUNT(*) FROM firewall_logs
UNION ALL SELECT 'security_alerts', COUNT(*) FROM security_alerts
UNION ALL SELECT 'network_flows', COUNT(*) FROM network_flows;