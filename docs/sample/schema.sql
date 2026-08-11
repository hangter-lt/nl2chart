-- =====================================================================
-- NL2Chart 示例数据库：nl2chart_demo
-- 用途：示例数据库脚本，覆盖销售、产品与库存、客户与订单、运营与营销、
--       人力资源等多个业务域，供 NL2Chart 演示与测试使用。
-- 日期使用 DATE_SUB(CURDATE(), ...) 相对当前日期生成，保证 README 中
-- "近6个月" 类问题在任何时间执行都能命中数据。
--
-- 表清单：
--   销售域:        sales              销售明细表
--   产品与库存域:  categories         产品品类表
--                  products           商品信息表
--                  inventory          库存明细表
--   客户与订单域:  customers          客户信息表
--                  orders             订单主表
--                  order_items        订单明细表
--   运营与营销域:  campaigns          营销活动表
--                  coupons            优惠券表
--                  traffic            流量统计表
--   人力资源域:    departments        部门表
--                  employees          员工表
--                  salaries           薪资表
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

-- =====================================================================
-- 产品与库存域
-- =====================================================================

-- ---------------------------------------------------------------------
-- 产品品类表：支持两级分类（parent_id 为 0 表示一级品类）
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS categories (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    name       VARCHAR(64)     NOT NULL                COMMENT '品类名称',
    parent_id  BIGINT UNSIGNED NOT NULL DEFAULT 0      COMMENT '父品类ID，0 表示一级品类',
    level      TINYINT         NOT NULL DEFAULT 1      COMMENT '层级：1=一级 2=二级',
    sort_order INT             NOT NULL DEFAULT 0      COMMENT '排序权重',
    is_active  TINYINT(1)      NOT NULL DEFAULT 1      COMMENT '是否启用：1=是 0=否',
    created_at DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
    PRIMARY KEY (id),
    KEY idx_parent (parent_id),
    KEY idx_level (level)
) ENGINE = InnoDB COMMENT = '产品品类表';

INSERT INTO categories (id, name, parent_id, level, sort_order, is_active) VALUES
    (1,  '数码家电', 0, 1, 10, 1),
    (2,  '数码配件', 0, 1, 20, 1),
    (3,  '智能穿戴', 0, 1, 30, 1),
    (4,  '智能音箱', 1, 2, 11, 1),
    (5,  '蓝牙耳机', 2, 2, 21, 1),
    (6,  '智能手表', 3, 2, 31, 1),
    (7,  '耳机配件', 2, 2, 22, 0),
    (8,  '手表配件', 3, 2, 32, 0);

-- ---------------------------------------------------------------------
-- 商品信息表：与 categories 关联，与 sales.product 按名称对应
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS products (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    sku         VARCHAR(32)     NOT NULL                COMMENT '商品SKU编码',
    name        VARCHAR(64)     NOT NULL                COMMENT '商品名称',
    category_id BIGINT UNSIGNED NOT NULL                COMMENT '所属品类ID',
    brand       VARCHAR(32)     NOT NULL DEFAULT ''     COMMENT '品牌',
    price       DECIMAL(10, 2)  NOT NULL                COMMENT '售价（元）',
    cost        DECIMAL(10, 2)  NOT NULL DEFAULT 0.00   COMMENT '成本（元）',
    status      ENUM('on_sale','off_sale','discontinued') NOT NULL DEFAULT 'on_sale' COMMENT '状态：在售/下架/停售',
    created_at  DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_sku (sku),
    KEY idx_category (category_id),
    KEY idx_status (status)
) ENGINE = InnoDB COMMENT = '商品信息表';

INSERT INTO products (id, sku, name, category_id, brand, price, cost, status) VALUES
    (1, 'SPK-001', '智能音箱',   4, '小度',   199.00,  120.00, 'on_sale'),
    (2, 'EAR-001', '蓝牙耳机',   5, '小米',   149.00,   80.00, 'on_sale'),
    (3, 'WCH-001', '智能手表',   6, '华米',   399.00,  240.00, 'on_sale'),
    (4, 'SPK-002', '迷你音箱',   4, '小度',    99.00,   55.00, 'on_sale'),
    (5, 'EAR-002', '降噪耳机',   5, '小米',   499.00,  300.00, 'on_sale'),
    (6, 'WCH-002', '运动手表',   6, '华米',   299.00,  180.00, 'off_sale'),
    (7, 'EAR-003', '有线耳机',   7, '小米',    39.00,   18.00, 'discontinued'),
    (8, 'WCH-003', '表带配件',   8, '华米',    49.00,   20.00, 'on_sale');

-- ---------------------------------------------------------------------
-- 库存明细表：按商品 + 仓库维度记录库存
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS inventory (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    product_id  BIGINT UNSIGNED NOT NULL                COMMENT '商品ID',
    warehouse   VARCHAR(32)     NOT NULL                COMMENT '仓库名称',
    quantity    INT             NOT NULL DEFAULT 0      COMMENT '库存数量',
    safety_stock INT            NOT NULL DEFAULT 0      COMMENT '安全库存',
    updated_at  DATETIME        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_product_warehouse (product_id, warehouse),
    KEY idx_warehouse (warehouse)
) ENGINE = InnoDB COMMENT = '库存明细表';

INSERT INTO inventory (product_id, warehouse, quantity, safety_stock) VALUES
    (1, '华东仓', 1200, 200),
    (1, '华北仓',  800, 200),
    (1, '华南仓',  950, 200),
    (2, '华东仓', 1500, 300),
    (2, '华北仓', 1100, 300),
    (2, '华南仓', 1300, 300),
    (3, '华东仓',  600, 150),
    (3, '华北仓',  450, 150),
    (3, '华南仓',  520, 150),
    (4, '华东仓',  900, 100),
    (5, '华东仓',  400, 100),
    (5, '华北仓',  350, 100),
    (6, '华南仓',   80, 100),
    (8, '华东仓', 2000, 300);

-- =====================================================================
-- 客户与订单域
-- =====================================================================

-- ---------------------------------------------------------------------
-- 客户信息表：与 sales.region 共享区域维度
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS customers (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    name        VARCHAR(32)     NOT NULL                COMMENT '客户姓名',
    phone       VARCHAR(20)     NOT NULL DEFAULT ''     COMMENT '手机号',
    email       VARCHAR(64)     NOT NULL DEFAULT ''     COMMENT '邮箱',
    region      VARCHAR(32)     NOT NULL                COMMENT '所在区域（华东/华北/华南）',
    level       ENUM('bronze','silver','gold','platinum') NOT NULL DEFAULT 'bronze' COMMENT '会员等级',
    gender      ENUM('M','F','U') NOT NULL DEFAULT 'U'  COMMENT '性别：M=男 F=女 U=未知',
    age         INT             NOT NULL DEFAULT 0      COMMENT '年龄',
    register_at DATETIME        NOT NULL                COMMENT '注册时间',
    PRIMARY KEY (id),
    KEY idx_region (region),
    KEY idx_level (level),
    KEY idx_register (register_at)
) ENGINE = InnoDB COMMENT = '客户信息表';

INSERT INTO customers (id, name, phone, email, region, level, gender, age, register_at) VALUES
    (1,  '张伟', '13800000001', 'zhangwei@example.com',   '华东', 'gold',     'M', 34, DATE_SUB(CURDATE(), INTERVAL 18 MONTH)),
    (2,  '王芳', '13800000002', 'wangfang@example.com',    '华东', 'silver',   'F', 28, DATE_SUB(CURDATE(), INTERVAL 15 MONTH)),
    (3,  '李娜', '13800000003', 'lina@example.com',        '华北', 'gold',     'F', 41, DATE_SUB(CURDATE(), INTERVAL 12 MONTH)),
    (4,  '刘强', '13800000004', 'liuqiang@example.com',    '华北', 'bronze',   'M', 23, DATE_SUB(CURDATE(), INTERVAL 9 MONTH)),
    (5,  '陈静', '13800000005', 'chenjing@example.com',    '华南', 'platinum', 'F', 45, DATE_SUB(CURDATE(), INTERVAL 20 MONTH)),
    (6,  '杨光', '13800000006', 'yangguang@example.com',   '华南', 'silver',   'M', 36, DATE_SUB(CURDATE(), INTERVAL 7 MONTH)),
    (7,  '赵敏', '13800000007', 'zhaomin@example.com',     '华东', 'gold',     'F', 29, DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    (8,  '黄磊', '13800000008', 'huanglei@example.com',    '华北', 'bronze',   'M', 27, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    (9,  '周婷', '13800000009', 'zhouting@example.com',    '华南', 'silver',   'F', 31, DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    (10, '吴昊', '13800000010', 'wuhao@example.com',       '华东', 'platinum', 'M', 38, DATE_SUB(CURDATE(), INTERVAL 14 MONTH));

-- ---------------------------------------------------------------------
-- 订单主表：与 customers 关联，状态覆盖全生命周期
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS orders (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    order_no     VARCHAR(32)     NOT NULL                COMMENT '订单编号',
    customer_id  BIGINT UNSIGNED NOT NULL                COMMENT '客户ID',
    status       ENUM('pending','paid','shipped','completed','cancelled','refunded') NOT NULL DEFAULT 'pending' COMMENT '订单状态',
    total_amount DECIMAL(12, 2)  NOT NULL                COMMENT '订单总金额（元）',
    paid_at      DATETIME        NULL                    COMMENT '支付时间',
    created_at   DATETIME        NOT NULL                COMMENT '下单时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_order_no (order_no),
    KEY idx_customer (customer_id),
    KEY idx_status (status),
    KEY idx_created (created_at)
) ENGINE = InnoDB COMMENT = '订单主表';

INSERT INTO orders (id, order_no, customer_id, status, total_amount, paid_at, created_at) VALUES
    (1,  'ORD20240601001', 1,  'completed',  896.00,  DATE_SUB(CURDATE(), INTERVAL 5 MONTH), DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    (2,  'ORD20240601002', 3,  'completed',  798.00,  DATE_SUB(CURDATE(), INTERVAL 5 MONTH), DATE_SUB(CURDATE(), INTERVAL 5 MONTH)),
    (3,  'ORD20240701001', 5,  'completed', 1497.00,  DATE_SUB(CURDATE(), INTERVAL 4 MONTH), DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    (4,  'ORD20240701002', 2,  'cancelled',  299.00,  NULL,                                 DATE_SUB(CURDATE(), INTERVAL 4 MONTH)),
    (5,  'ORD20240801001', 7,  'completed',  548.00,  DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    (6,  'ORD20240801002', 6,  'shipped',   1098.00,  DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    (7,  'ORD20240901001', 10, 'completed',  996.00,  DATE_SUB(CURDATE(), INTERVAL 2 MONTH), DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    (8,  'ORD20240901002', 8,  'pending',    199.00,  NULL,                                 DATE_SUB(CURDATE(), INTERVAL 2 MONTH)),
    (9,  'ORD20241001001', 9,  'paid',       449.00,  DATE_SUB(CURDATE(), INTERVAL 1 MONTH), DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    (10, 'ORD20241001002', 1,  'refunded',   399.00,  DATE_SUB(CURDATE(), INTERVAL 1 MONTH), DATE_SUB(CURDATE(), INTERVAL 1 MONTH)),
    (11, 'ORD20241101001', 4,  'completed',  248.00,  DATE_SUB(CURDATE(), INTERVAL 0 MONTH), DATE_SUB(CURDATE(), INTERVAL 0 MONTH)),
    (12, 'ORD20241101002', 5,  'completed', 1895.00,  DATE_SUB(CURDATE(), INTERVAL 0 MONTH), DATE_SUB(CURDATE(), INTERVAL 0 MONTH));

-- ---------------------------------------------------------------------
-- 订单明细表：与 orders、products 关联
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS order_items (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    order_id    BIGINT UNSIGNED NOT NULL                COMMENT '订单ID',
    product_id  BIGINT UNSIGNED NOT NULL                COMMENT '商品ID',
    quantity    INT             NOT NULL                COMMENT '购买数量',
    unit_price  DECIMAL(10, 2)  NOT NULL                COMMENT '成交单价（元）',
    subtotal    DECIMAL(12, 2)  NOT NULL                COMMENT '小计金额（元）',
    PRIMARY KEY (id),
    KEY idx_order (order_id),
    KEY idx_product (product_id)
) ENGINE = InnoDB COMMENT = '订单明细表';

INSERT INTO order_items (order_id, product_id, quantity, unit_price, subtotal) VALUES
    (1,  1, 2, 199.00, 398.00),
    (1,  2, 1, 149.00, 149.00),
    (1,  3, 1, 349.00, 349.00),
    (2,  3, 2, 399.00, 798.00),
    (3,  1, 3, 199.00, 597.00),
    (3,  5, 2, 450.00, 900.00),
    (4,  6, 1, 299.00, 299.00),
    (5,  2, 1, 149.00, 149.00),
    (5,  4, 4,  99.00, 396.00),
    (5,  8, 1,  49.00,  49.00),
    (6,  3, 1, 399.00, 399.00),
    (6,  5, 1, 499.00, 499.00),
    (6,  8, 4,  49.00, 200.00),
    (7,  1, 2, 199.00, 398.00),
    (7,  3, 1, 349.00, 349.00),
    (7,  5, 1, 249.00, 249.00),
    (8,  4, 1, 199.00, 199.00),
    (9,  5, 1, 449.00, 449.00),
    (10, 3, 1, 399.00, 399.00),
    (11, 2, 1, 149.00, 149.00),
    (11, 4, 1,  99.00,  99.00),
    (12, 1, 3, 199.00, 597.00),
    (12, 3, 2, 399.00, 798.00),
    (12, 5, 1, 500.00, 500.00);

-- =====================================================================
-- 运营与营销域
-- =====================================================================

-- ---------------------------------------------------------------------
-- 营销活动表：覆盖多种渠道与状态
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS campaigns (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    name       VARCHAR(64)     NOT NULL                COMMENT '活动名称',
    channel    ENUM('search','social','email','affiliate','display') NOT NULL COMMENT '投放渠道',
    start_date DATE            NOT NULL                COMMENT '开始日期',
    end_date   DATE            NOT NULL                COMMENT '结束日期',
    budget     DECIMAL(12, 2)  NOT NULL                COMMENT '预算（元）',
    spent      DECIMAL(12, 2)  NOT NULL DEFAULT 0.00   COMMENT '已花费（元）',
    status     ENUM('draft','running','paused','ended') NOT NULL DEFAULT 'draft' COMMENT '活动状态',
    PRIMARY KEY (id),
    KEY idx_channel (channel),
    KEY idx_status (status),
    KEY idx_date_range (start_date, end_date)
) ENGINE = InnoDB COMMENT = '营销活动表';

INSERT INTO campaigns (id, name, channel, start_date, end_date, budget, spent, status) VALUES
    (1, '618大促搜索投放',   'search',    DATE_SUB(CURDATE(), INTERVAL 6 MONTH), DATE_SUB(CURDATE(), INTERVAL 5 MONTH), 100000.00,  92300.00, 'ended'),
    (2, '双11预热社交投放',  'social',    DATE_SUB(CURDATE(), INTERVAL 5 MONTH), DATE_SUB(CURDATE(), INTERVAL 4 MONTH), 200000.00, 187500.00, 'ended'),
    (3, '老客挽回邮件营销',  'email',     DATE_SUB(CURDATE(), INTERVAL 4 MONTH), DATE_SUB(CURDATE(), INTERVAL 3 MONTH),  30000.00,  28600.00, 'ended'),
    (4, '新品首发联盟投放',  'affiliate', DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_SUB(CURDATE(), INTERVAL 2 MONTH),  80000.00,  75400.00, 'ended'),
    (5, '品牌展示广告',      'display',   DATE_SUB(CURDATE(), INTERVAL 2 MONTH), DATE_SUB(CURDATE(), INTERVAL 1 MONTH),  50000.00,  48200.00, 'ended'),
    (6, '双12预热社交投放',  'social',    DATE_SUB(CURDATE(), INTERVAL 1 MONTH), DATE_ADD(CURDATE(), INTERVAL 1 MONTH), 150000.00,  62300.00, 'running'),
    (7, '搜索品牌词常投',    'search',    DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_ADD(CURDATE(), INTERVAL 3 MONTH), 120000.00,  45800.00, 'running'),
    (8, '会员日邮件召回',    'email',     DATE_SUB(CURDATE(), INTERVAL 0 MONTH), DATE_ADD(CURDATE(), INTERVAL 0 MONTH),  15000.00,   3200.00, 'paused');

-- ---------------------------------------------------------------------
-- 优惠券表：与 campaigns 关联，支持多种折扣类型
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS coupons (
    id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    code            VARCHAR(32)     NOT NULL                COMMENT '优惠码',
    campaign_id     BIGINT UNSIGNED NOT NULL                COMMENT '所属活动ID',
    discount_type   ENUM('fixed','percentage') NOT NULL     COMMENT '折扣类型：fixed=满减 percentage=百分比',
    discount_value  DECIMAL(10, 2)  NOT NULL                COMMENT '折扣值：满减金额或百分比',
    min_amount      DECIMAL(10, 2)  NOT NULL DEFAULT 0.00   COMMENT '使用门槛（元）',
    valid_from      DATETIME        NOT NULL                COMMENT '生效时间',
    valid_to        DATETIME        NOT NULL                COMMENT '失效时间',
    total_quota     INT             NOT NULL DEFAULT 0      COMMENT '发放总量，0 表示不限',
    used_count      INT             NOT NULL DEFAULT 0      COMMENT '已使用数量',
    status          ENUM('active','expired','disabled') NOT NULL DEFAULT 'active' COMMENT '优惠券状态',
    PRIMARY KEY (id),
    UNIQUE KEY uk_code (code),
    KEY idx_campaign (campaign_id),
    KEY idx_status (status)
) ENGINE = InnoDB COMMENT = '优惠券表';

INSERT INTO coupons (id, code, campaign_id, discount_type, discount_value, min_amount, valid_from, valid_to, total_quota, used_count, status) VALUES
    (1, 'SAVE50',     1, 'fixed',      50.00, 200.00, DATE_SUB(CURDATE(), INTERVAL 6 MONTH), DATE_SUB(CURDATE(), INTERVAL 5 MONTH), 1000,  856, 'expired'),
    (2, 'PCT10',      2, 'percentage', 10.00, 100.00, DATE_SUB(CURDATE(), INTERVAL 5 MONTH), DATE_SUB(CURDATE(), INTERVAL 4 MONTH), 5000, 4230, 'expired'),
    (3, 'WELCOME20',  3, 'fixed',      20.00,   0.00, DATE_SUB(CURDATE(), INTERVAL 4 MONTH), DATE_SUB(CURDATE(), INTERVAL 3 MONTH), 2000, 1789, 'expired'),
    (4, 'AFFILIATE30',4, 'fixed',      30.00, 150.00, DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_SUB(CURDATE(), INTERVAL 2 MONTH),  800,  745, 'expired'),
    (5, 'BRAND15',    5, 'percentage', 15.00,  50.00, DATE_SUB(CURDATE(), INTERVAL 2 MONTH), DATE_SUB(CURDATE(), INTERVAL 1 MONTH), 3000, 2890, 'expired'),
    (6, 'DOUBLE12',   6, 'fixed',     120.00, 500.00, DATE_SUB(CURDATE(), INTERVAL 1 MONTH), DATE_ADD(CURDATE(), INTERVAL 1 MONTH), 2000,  432, 'active'),
    (7, 'SEARCH80',   7, 'fixed',      80.00, 300.00, DATE_SUB(CURDATE(), INTERVAL 3 MONTH), DATE_ADD(CURDATE(), INTERVAL 3 MONTH), 1500,  586, 'active'),
    (8, 'MEMBERDAY',  8, 'percentage', 20.00,   0.00, DATE_SUB(CURDATE(), INTERVAL 0 MONTH), DATE_ADD(CURDATE(), INTERVAL 0 MONTH), 1000,   45, 'disabled');

-- ---------------------------------------------------------------------
-- 流量统计表：按日期 + 渠道记录站点流量
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS traffic (
    id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    stat_date       DATE            NOT NULL                COMMENT '统计日期',
    channel         VARCHAR(32)     NOT NULL                COMMENT '流量渠道',
    page_views      INT             NOT NULL DEFAULT 0      COMMENT '页面浏览量PV',
    unique_visitors INT             NOT NULL DEFAULT 0      COMMENT '独立访客数UV',
    new_visitors    INT             NOT NULL DEFAULT 0      COMMENT '新访客数',
    bounce_rate     DECIMAL(5, 2)   NOT NULL DEFAULT 0.00   COMMENT '跳出率（百分比）',
    avg_duration    INT             NOT NULL DEFAULT 0      COMMENT '平均停留时长（秒）',
    PRIMARY KEY (id),
    UNIQUE KEY uk_date_channel (stat_date, channel),
    KEY idx_channel (channel),
    KEY idx_stat_date (stat_date)
) ENGINE = InnoDB COMMENT = '流量统计表';

-- 流量数据：3 个渠道 x 近 6 个月（每月取 1 号代表当日数据）
INSERT INTO traffic (stat_date, channel, page_views, unique_visitors, new_visitors, bounce_rate, avg_duration) VALUES
    (DATE_SUB(CURDATE(), INTERVAL 5 MONTH), 'search',    18500,  9200, 4100, 38.50, 165),
    (DATE_SUB(CURDATE(), INTERVAL 5 MONTH), 'social',    12300,  7800, 5600, 52.30,  98),
    (DATE_SUB(CURDATE(), INTERVAL 5 MONTH), 'direct',     8700,  5400, 1200, 28.70, 220),
    (DATE_SUB(CURDATE(), INTERVAL 4 MONTH), 'search',    21300, 10800, 4800, 36.20, 178),
    (DATE_SUB(CURDATE(), INTERVAL 4 MONTH), 'social',    15600,  9500, 6100, 50.10, 105),
    (DATE_SUB(CURDATE(), INTERVAL 4 MONTH), 'direct',     9200,  5700, 1350, 27.90, 235),
    (DATE_SUB(CURDATE(), INTERVAL 3 MONTH), 'search',    24800, 12500, 5300, 35.80, 182),
    (DATE_SUB(CURDATE(), INTERVAL 3 MONTH), 'social',    18900, 11200, 6800, 48.50, 112),
    (DATE_SUB(CURDATE(), INTERVAL 3 MONTH), 'direct',    10100,  6300, 1500, 26.50, 248),
    (DATE_SUB(CURDATE(), INTERVAL 2 MONTH), 'search',    28500, 14200, 5900, 34.20, 190),
    (DATE_SUB(CURDATE(), INTERVAL 2 MONTH), 'social',    22400, 13100, 7200, 47.30, 118),
    (DATE_SUB(CURDATE(), INTERVAL 2 MONTH), 'direct',    11500,  7100, 1700, 25.80, 255),
    (DATE_SUB(CURDATE(), INTERVAL 1 MONTH), 'search',    32100, 16100, 6500, 33.50, 198),
    (DATE_SUB(CURDATE(), INTERVAL 1 MONTH), 'social',    25800, 15300, 7800, 46.10, 125),
    (DATE_SUB(CURDATE(), INTERVAL 1 MONTH), 'direct',    12800,  7900, 1850, 24.90, 268),
    (DATE_SUB(CURDATE(), INTERVAL 0 MONTH), 'search',    35600, 17800, 7100, 32.80, 205),
    (DATE_SUB(CURDATE(), INTERVAL 0 MONTH), 'social',    29100, 17200, 8400, 45.20, 132),
    (DATE_SUB(CURDATE(), INTERVAL 0 MONTH), 'direct',    14200,  8700, 2000, 24.10, 275);

-- =====================================================================
-- 人力资源域
-- =====================================================================

-- ---------------------------------------------------------------------
-- 部门表：支持多级组织架构（parent_id 为 0 表示顶级部门）
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS departments (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    name       VARCHAR(32)     NOT NULL                COMMENT '部门名称',
    parent_id  BIGINT UNSIGNED NOT NULL DEFAULT 0      COMMENT '上级部门ID，0 表示顶级部门',
    manager_id BIGINT UNSIGNED NOT NULL DEFAULT 0      COMMENT '部门负责人员工ID',
    headcount  INT             NOT NULL DEFAULT 0      COMMENT '编制人数',
    is_active  TINYINT(1)      NOT NULL DEFAULT 1      COMMENT '是否启用：1=是 0=否',
    PRIMARY KEY (id),
    KEY idx_parent (parent_id)
) ENGINE = InnoDB COMMENT = '部门表';

INSERT INTO departments (id, name, parent_id, manager_id, headcount, is_active) VALUES
    (1, '总经办',     0, 1,  5, 1),
    (2, '产品中心',   1, 2, 20, 1),
    (3, '研发部',     2, 3, 35, 1),
    (4, '设计部',     2, 4, 12, 1),
    (5, '运营中心',   1, 5, 18, 1),
    (6, '市场部',     5, 6, 10, 1),
    (7, '客服部',     5, 7, 15, 1),
    (8, '人力资源部', 1, 8,  8, 1),
    (9, '财务部',     1, 9,  6, 1),
    (10,'海外事业部', 1, 0,  0, 0);

-- ---------------------------------------------------------------------
-- 员工表：与 departments 关联，覆盖多种在职状态
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS employees (
    id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    name          VARCHAR(32)     NOT NULL                COMMENT '员工姓名',
    department_id BIGINT UNSIGNED NOT NULL                COMMENT '所属部门ID',
    position      VARCHAR(32)     NOT NULL                COMMENT '职位',
    gender        ENUM('M','F')   NOT NULL                COMMENT '性别：M=男 F=女',
    age           INT             NOT NULL DEFAULT 0      COMMENT '年龄',
    entry_date    DATE            NOT NULL                COMMENT '入职日期',
    leave_date    DATE            NULL                    COMMENT '离职日期，NULL 表示在职',
    status        ENUM('probation','active','leave','resigned') NOT NULL DEFAULT 'active' COMMENT '在职状态',
    PRIMARY KEY (id),
    KEY idx_department (department_id),
    KEY idx_status (status),
    KEY idx_entry (entry_date)
) ENGINE = InnoDB COMMENT = '员工表';

INSERT INTO employees (id, name, department_id, position, gender, age, entry_date, leave_date, status) VALUES
    (1,  '马云',   1, 'CEO',           'M', 52, DATE_SUB(CURDATE(), INTERVAL 60 MONTH), NULL,                                 'active'),
    (2,  '张英',   2, '产品总监',       'F', 45, DATE_SUB(CURDATE(), INTERVAL 48 MONTH), NULL,                                 'active'),
    (3,  '王峰',   3, '研发经理',       'M', 38, DATE_SUB(CURDATE(), INTERVAL 42 MONTH), NULL,                                 'active'),
    (4,  '李静',   4, '设计经理',       'F', 36, DATE_SUB(CURDATE(), INTERVAL 36 MONTH), NULL,                                 'active'),
    (5,  '陈强',   5, '运营总监',       'M', 41, DATE_SUB(CURDATE(), INTERVAL 40 MONTH), NULL,                                 'active'),
    (6,  '刘洋',   6, '市场经理',       'M', 34, DATE_SUB(CURDATE(), INTERVAL 30 MONTH), NULL,                                 'active'),
    (7,  '赵敏',   7, '客服主管',       'F', 32, DATE_SUB(CURDATE(), INTERVAL 24 MONTH), NULL,                                 'active'),
    (8,  '孙莉',   8, 'HR经理',         'F', 39, DATE_SUB(CURDATE(), INTERVAL 38 MONTH), NULL,                                 'active'),
    (9,  '周涛',   9, '财务经理',       'M', 43, DATE_SUB(CURDATE(), INTERVAL 44 MONTH), NULL,                                 'active'),
    (10, '吴磊',   3, '后端工程师',     'M', 28, DATE_SUB(CURDATE(), INTERVAL 20 MONTH), NULL,                                 'active'),
    (11, '郑爽',   3, '前端工程师',     'F', 26, DATE_SUB(CURDATE(), INTERVAL 14 MONTH), NULL,                                 'active'),
    (12, '冯刚',   3, '测试工程师',     'M', 30, DATE_SUB(CURDATE(), INTERVAL 18 MONTH), NULL,                                 'active'),
    (13, '陈晨',   4, 'UI设计师',       'F', 27, DATE_SUB(CURDATE(), INTERVAL 12 MONTH), NULL,                                 'active'),
    (14, '褚旭',   6, '市场专员',       'M', 25, DATE_SUB(CURDATE(), INTERVAL 6 MONTH),  NULL,                                 'probation'),
    (15, '卫华',   7, '客服专员',       'F', 24, DATE_SUB(CURDATE(), INTERVAL 3 MONTH),  NULL,                                 'probation'),
    (16, '蒋欣',   8, 'HR专员',         'F', 28, DATE_SUB(CURDATE(), INTERVAL 8 MONTH),  NULL,                                 'active'),
    (17, '韩梅',   9, '会计',           'F', 33, DATE_SUB(CURDATE(), INTERVAL 28 MONTH), NULL,                                 'active'),
    (18, '杨光',   3, '算法工程师',     'M', 31, DATE_SUB(CURDATE(), INTERVAL 22 MONTH), NULL,                                 'leave'),
    (19, '朱莉',   4, '视觉设计师',     'F', 29, DATE_SUB(CURDATE(), INTERVAL 16 MONTH), DATE_SUB(CURDATE(), INTERVAL 2 MONTH), 'resigned'),
    (20, '秦宇',   6, '市场专员',       'M', 27, DATE_SUB(CURDATE(), INTERVAL 26 MONTH), DATE_SUB(CURDATE(), INTERVAL 1 MONTH), 'resigned');

-- ---------------------------------------------------------------------
-- 薪资表：按员工 + 生效日期记录薪资变更历史
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS salaries (
    id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
    employee_id    BIGINT UNSIGNED NOT NULL                COMMENT '员工ID',
    base_salary    DECIMAL(10, 2)  NOT NULL                COMMENT '基本工资（元/月）',
    bonus          DECIMAL(10, 2)  NOT NULL DEFAULT 0.00   COMMENT '绩效奖金（元/月）',
    allowance      DECIMAL(10, 2)  NOT NULL DEFAULT 0.00   COMMENT '津贴（元/月）',
    effective_date DATE            NOT NULL                COMMENT '生效日期',
    PRIMARY KEY (id),
    KEY idx_employee (employee_id),
    KEY idx_effective (effective_date)
) ENGINE = InnoDB COMMENT = '薪资表';

INSERT INTO salaries (employee_id, base_salary, bonus, allowance, effective_date) VALUES
    (1,  50000.00, 20000.00, 5000.00, DATE_SUB(CURDATE(), INTERVAL 60 MONTH)),
    (1,  60000.00, 25000.00, 5000.00, DATE_SUB(CURDATE(), INTERVAL 24 MONTH)),
    (2,  30000.00, 10000.00, 3000.00, DATE_SUB(CURDATE(), INTERVAL 48 MONTH)),
    (2,  35000.00, 12000.00, 3000.00, DATE_SUB(CURDATE(), INTERVAL 12 MONTH)),
    (3,  28000.00,  8000.00, 2000.00, DATE_SUB(CURDATE(), INTERVAL 42 MONTH)),
    (3,  32000.00, 10000.00, 2000.00, DATE_SUB(CURDATE(), INTERVAL 18 MONTH)),
    (4,  25000.00,  7000.00, 2000.00, DATE_SUB(CURDATE(), INTERVAL 36 MONTH)),
    (5,  30000.00, 10000.00, 3000.00, DATE_SUB(CURDATE(), INTERVAL 40 MONTH)),
    (6,  22000.00,  6000.00, 1500.00, DATE_SUB(CURDATE(), INTERVAL 30 MONTH)),
    (7,  18000.00,  5000.00, 1500.00, DATE_SUB(CURDATE(), INTERVAL 24 MONTH)),
    (8,  25000.00,  8000.00, 2000.00, DATE_SUB(CURDATE(), INTERVAL 38 MONTH)),
    (9,  28000.00,  9000.00, 2000.00, DATE_SUB(CURDATE(), INTERVAL 44 MONTH)),
    (10, 15000.00,  4000.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 20 MONTH)),
    (10, 18000.00,  5000.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 8 MONTH)),
    (11, 14000.00,  3500.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 14 MONTH)),
    (12, 14000.00,  3500.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 18 MONTH)),
    (13, 13000.00,  3000.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 12 MONTH)),
    (14, 10000.00,  2000.00,  500.00, DATE_SUB(CURDATE(), INTERVAL 6 MONTH)),
    (15,  9000.00,  1800.00,  500.00, DATE_SUB(CURDATE(), INTERVAL 3 MONTH)),
    (16, 13000.00,  3000.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 8 MONTH)),
    (17, 16000.00,  4000.00, 1500.00, DATE_SUB(CURDATE(), INTERVAL 28 MONTH)),
    (18, 22000.00,  6000.00, 1500.00, DATE_SUB(CURDATE(), INTERVAL 22 MONTH)),
    (19, 14000.00,  3500.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 16 MONTH)),
    (20, 13000.00,  3000.00, 1000.00, DATE_SUB(CURDATE(), INTERVAL 26 MONTH));
