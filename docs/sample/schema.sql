-- =====================================================================
-- NL2Chart 示例数据库：nl2chart_demo
-- 用途：M5-3 样例数据。提供一张 sales 销售明细表 + 近 6 个月的演示数据。
-- 日期使用 DATE_SUB(CURDATE(), ...) 相对当前日期生成，保证 README 中
-- "近6个月" 类问题在任何时间执行都能命中数据。
--
-- 导入方式：
--   mysql -u <user> -p < docs/sample/schema.sql
-- =====================================================================

CREATE DATABASE IF NOT EXISTS nl2chart_demo DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
USE nl2chart_demo;

-- ---------------------------------------------------------------------
-- 销售明细表
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sales (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    region     VARCHAR(32)     NOT NULL                COMMENT '区域（华东/华北/华南）',
    product    VARCHAR(64)     NOT NULL                COMMENT '产品名称',
    category   VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '产品品类',
    amount     DECIMAL(12, 2)  NOT NULL                COMMENT '销售额（元）',
    quantity   INT             NOT NULL DEFAULT 0      COMMENT '销售数量',
    order_date DATE            NOT NULL                COMMENT '下单日期',
    PRIMARY KEY (id),
    KEY idx_region (region),
    KEY idx_product (product),
    KEY idx_order_date (order_date)
) ENGINE = InnoDB COMMENT = '销售明细表';

-- ---------------------------------------------------------------------
-- 演示数据：3 个区域 x 3 个产品 x 近 6 个月
-- ---------------------------------------------------------------------
INSERT INTO sales (region, product, category, amount, quantity, order_date) VALUES
    -- 华东
    ('华东', '智能音箱',   '数码家电', 128000.00, 640, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件',  96000.00, 800, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 152000.00, 380, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华东', '智能音箱',   '数码家电', 136500.00, 682, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件', 104000.00, 867, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 164000.00, 410, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华东', '智能音箱',   '数码家电', 141000.00, 705, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件', 118000.00, 983, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 173500.00, 434, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华东', '智能音箱',   '数码家电', 149000.00, 745, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件', 125000.00, 1042, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 181000.00, 452, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华东', '智能音箱',   '数码家电', 155000.00, 775, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件', 132000.00, 1100, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 189500.00, 474, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华东', '智能音箱',   '数码家电', 162000.00, 810, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华东', '蓝牙耳机',   '数码配件', 141000.00, 1175, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华东', '智能手表',   '智能穿戴', 196000.00, 490, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    -- 华北
    ('华北', '智能音箱',   '数码家电', 112000.00, 560, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 108000.00, 900, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 138000.00, 345, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华北', '智能音箱',   '数码家电', 119500.00, 597, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 115000.00, 958, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 146500.00, 366, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华北', '智能音箱',   '数码家电', 126000.00, 630, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 122000.00, 1017, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 154000.00, 385, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华北', '智能音箱',   '数码家电', 133000.00, 665, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 129000.00, 1075, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 161500.00, 404, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华北', '智能音箱',   '数码家电', 140000.00, 700, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 136000.00, 1133, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 169000.00, 423, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华北', '智能音箱',   '数码家电', 147000.00, 735, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华北', '蓝牙耳机',   '数码配件', 143000.00, 1192, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华北', '智能手表',   '智能穿戴', 176500.00, 441, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    -- 华南
    ('华南', '智能音箱',   '数码家电', 120000.00, 600, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件',  88000.00, 733, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 145000.00, 363, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    ('华南', '智能音箱',   '数码家电', 127500.00, 637, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件',  95000.00, 792, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 152500.00, 381, DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    ('华南', '智能音箱',   '数码家电', 135000.00, 675, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件', 102000.00, 850, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 160000.00, 400, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    ('华南', '智能音箱',   '数码家电', 142500.00, 712, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件', 109000.00, 908, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 167500.00, 419, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    ('华南', '智能音箱',   '数码家电', 150000.00, 750, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件', 116000.00, 967, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 175000.00, 438, DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    ('华南', '智能音箱',   '数码家电', 157500.00, 787, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华南', '蓝牙耳机',   '数码配件', 123000.00, 1025, DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    ('华南', '智能手表',   '智能穿戴', 182500.00, 456, DATE_SUB(CURDATE(), INTERVAL 0 MONTH));
