package datasource

import (
	"reflect"
	"testing"
)

// TestDetectWritePrivileges 验证写权限关键字检测的纯逻辑。
func TestDetectWritePrivileges(t *testing.T) {
	mysqlWords := []string{"INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "REFERENCES", "INDEX", "ALL"}
	cases := []struct {
		name string
		raw  string
		word []string
		want []string
	}{
		{
			name: "select only grant",
			raw:  "GRANT SELECT ON `db`.* TO 'reader'@'%'",
			word: mysqlWords,
			want: nil,
		},
		{
			name: "usage grant",
			raw:  "GRANT USAGE ON *.* TO 'reader'@'%'",
			word: mysqlWords,
			want: nil,
		},
		{
			name: "all privileges grant",
			raw:  "GRANT ALL PRIVILEGES ON *.* TO 'root'@'%'",
			word: mysqlWords,
			want: []string{"ALL"},
		},
		{
			name: "insert and update grant",
			raw:  "GRANT INSERT, UPDATE ON `db`.`t` TO 'writer'@'%'",
			word: mysqlWords,
			want: []string{"INSERT", "UPDATE"},
		},
		{
			name: "case insensitive",
			raw:  "grant insert on db.t to u",
			word: []string{"INSERT"},
			want: []string{"INSERT"},
		},
		{
			name: "oracle any table privilege",
			raw:  "SELECT PRIVILEGE FROM SESSION_PRIVS -> INSERT ANY TABLE",
			word: []string{"INSERT ANY TABLE", "UPDATE ANY TABLE"},
			want: []string{"INSERT ANY TABLE"},
		},
		{
			name: "word boundary avoids substring",
			raw:  "REFERENCES ALL",
			word: []string{"REFERENCE"},
			want: nil,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := detectWritePrivileges(c.raw, c.word)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("detectWritePrivileges(%q, %v) = %v, want %v", c.raw, c.word, got, c.want)
			}
		})
	}
}

// TestWritePrivilegeRE 验证词边界正则：多词条与词边界行为。
func TestWritePrivilegeRE(t *testing.T) {
	re := writePrivilegeRE([]string{"ALL", "INSERT"})
	if !re.MatchString("GRANT ALL PRIVILEGES ON *.*") {
		t.Error("regex should match ALL in grant string")
	}
	if re.MatchString("SELECT INSTANCE FROM x") {
		t.Error("regex should not match INSTANCE")
	}
	if re.MatchString("INSERTION") {
		t.Error("regex should not match substring INSERT inside INSERTION")
	}
}