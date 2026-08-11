package datasource

import "testing"

// TestValidateSQL 验证 ValidateSQL 的放行/拒绝行为：
// 合法的只读查询应通过校验，写入类、危险或多语句拼接的 SQL 应被拒绝。
func TestValidateSQL(t *testing.T) {
	// 合法 SQL：只读 SELECT/SHOW 查询（含注释、字符串、WITH、LIMIT/OFFSET 等变体）
	valid := []string{
		"SELECT * FROM orders",
		"select id, name from users where status = 'active'",
		"SELECT count(*) AS total, region FROM sales GROUP BY region ORDER BY total DESC",
		"SELECT * FROM orders LIMIT 10 OFFSET 5",
		"SELECT IFNULL(price, 0) AS p FROM products",
		"WITH recent AS (SELECT * FROM sales WHERE created_at > NOW() - INTERVAL 6 MONTH) SELECT * FROM recent",
		"WITH RECURSIVE cte AS (SELECT 1) SELECT * FROM cte",
		"SHOW TABLES",
		"SHOW DATABASES",
		"SHOW COLUMNS FROM orders",
		"SHOW VARIABLES LIKE '%version%'",
		"SELECT 1",
		"SELECT '-- not a comment'",
		"SELECT 'a;b' AS x",
		"SELECT `update_time` FROM orders",
		"SELECT * FROM orders WHERE note = 'delete all'",
		"SELECT * FROM orders;",
		"SELECT * FROM orders WHERE x = 1; -- trailing comment",
		"/* header */ SELECT * FROM orders",
		"SELECT * FROM orders -- comment\nWHERE id > 100",
		"SELECT * FROM t WHERE name LIKE '50%'",
	}

	// 非法 SQL：写入/删除等变更操作、危险语句、未闭合引号/注释及多语句拼接等
	invalid := []string{
		"",
		"   ",
		"INSERT INTO t VALUES (1)",
		"UPDATE t SET x = 1",
		"DELETE FROM t",
		"DROP TABLE t",
		"ALTER TABLE t ADD c INT",
		"GRANT ALL ON *.* TO 'u'@'%'",
		"CREATE TABLE t (id INT)",
		"TRUNCATE TABLE t",
		"LOAD DATA INFILE '/etc/passwd' INTO TABLE t",
		"EXEC sp_do_evil",
		"REPLACE INTO t VALUES (1)",
		"CALL do_something()",
		"USE testdb",
		"LOCK TABLES t WRITE",
		"SELECT * FROM t INTO OUTFILE '/tmp/x'",
		"SELECT * FROM t PROCEDURE ANALYSE()",
		"SELECT * FROM t FOR UPDATE",
		"SELECT * FROM t; DELETE FROM t",
		"SELECT 1; SELECT 2",
		"SELECT 1; DROP TABLE t",
		"SHOW CREATE TABLE t",
		"(SELECT 1)",
		"EXPLAIN SELECT * FROM t",
		"SELECT 'abc",
		"SELECT /* unterminated",
		"SET @x = 1",
	}

	// 合法语句必须全部通过校验
	for _, s := range valid {
		if err := ValidateSQL(s); err != nil {
			t.Errorf("ValidateSQL(%q) should be valid, got: %v", s, err)
		}
	}

	// 非法语句必须全部被拒绝
	for _, s := range invalid {
		if err := ValidateSQL(s); err == nil {
			t.Errorf("ValidateSQL(%q) should be invalid, got nil error", s)
		}
	}
}
