package config

import "testing"

func TestGetEnvInt(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"未设置回退默认值", "", 1024},
		{"合法整数", "2048", 2048},
		{"非法字符串回退默认值", "abc", 1024},
		{"零与负数回退默认值", "0", 1024},
		{"负数回退默认值", "-5", 1024},
		{"空白裁剪后合法", " 60 ", 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEST_LLM_INT", tc.raw)
			if got := getEnvInt("TEST_LLM_INT", 1024); got != tc.want {
				t.Fatalf("getEnvInt(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}
