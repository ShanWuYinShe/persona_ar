package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// envVarLineRe 匹配 .env.example 里「变量名=值」行首的变量名声明（忽略空行与 # 注释行）。
var envVarLineRe = regexp.MustCompile(`^([A-Z][A-Z0-9_]+)=`)

// longAlnumRunRe 匹配长度不小于 32 的纯字母数字连续串，用于拦截误粘进模板的真实密钥。
var longAlnumRunRe = regexp.MustCompile(`[A-Za-z0-9]{32,}`)

// dockerfileOnlyVars 是仅由构建期消费、不由 Go 代码读取的变量白名单：
// APP_VERSION、APP_COMMIT 由 server/Dockerfile 的 ARG 接收后经 ldflags 注入
// internal/api 的 ServerVersion / BuildCommit 两个包级变量，Go 源码里不会出现
// 这两个环境变量名本身，故必须豁免「模板声明须有代码读取」的校验。
var dockerfileOnlyVars = map[string]bool{
	"APP_VERSION": true,
	"APP_COMMIT":  true,
}

// TestEnvExampleDeclaredVarsAreReadByCode 校验仓库根 .env.example 里声明的每个变量
// 都确实在 server 的非测试 Go 代码里被读取，防止 PERSONA_NAME / PERSONA_ROLE
// 那类「模板/compose 声明了但代码零读取」的死变量复发（此前只能靠人肉发现，
// 最后由删除透传的提交收尾）。变量名用 strings.Contains 在源码原文里宽松匹配：
// 注释里出现变量名也算命中，可能放过极少数假阳性，但换来实现简单、零维护。
//
// 校验方向是单向的（模板 → 代码）：代码里读了但模板没写的变量不在本测试职责内，
// 因为测试专用变量只在 _test.go 里用，本就不该进部署模板；反向校验会误报。
func TestEnvExampleDeclaredVarsAreReadByCode(t *testing.T) {
	// 用 runtime.Caller 定位当前文件目录拼相对路径，不依赖测试进程的工作目录。
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("无法用 runtime.Caller 定位当前测试文件路径")
	}
	configDir := filepath.Dir(thisFile) // server/internal/config
	// configDir 上溯两级是 server/（Go 源码根），再上溯一级到仓库根才是 .env.example。
	serverRoot := filepath.Join(configDir, "..", "..")
	envPath := filepath.Join(configDir, "..", "..", "..", ".env.example")

	rawBytes, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("读取 .env.example 失败（路径 %s）：%v", envPath, err)
	}
	raw := string(rawBytes)
	declared := parseEnvExampleVars(raw)
	if len(declared) == 0 {
		t.Fatalf(".env.example（%s）里没有解析到任何变量声明，模板格式可能已经变更", envPath)
	}

	// 内容守卫：真实密钥绝不能粘进要提交进仓库的模板。
	if strings.Contains(raw, "sk-") {
		t.Errorf(".env.example 里出现 sk- 前缀，疑似真实 API 密钥被粘进了模板，请移除并改用占位值")
	}
	if hits := longAlnumRunRe.FindAllString(raw, -1); len(hits) > 0 {
		t.Errorf(".env.example 里出现 %d 段长度不小于 32 的纯字母数字长串，疑似真实密钥被粘进了模板：%s", len(hits), strings.Join(hits, ", "))
	}

	codeText, fileCount := readServerGoSources(t, serverRoot)
	if fileCount == 0 {
		t.Fatalf("在 %s 下没有找到任何非测试 .go 文件，无法校验变量是否被代码读取", serverRoot)
	}

	var unread []string
	for _, name := range declared {
		if dockerfileOnlyVars[name] {
			continue
		}
		if !strings.Contains(codeText, name) {
			unread = append(unread, name)
		}
	}
	if len(unread) > 0 {
		t.Errorf(".env.example 声明的 %d 个变量在 server 非测试 Go 代码里找不到读取：%s。要么给这些变量加读取代码，要么从模板/compose 里删除声明，不要留死变量。", len(unread), strings.Join(unread, ", "))
	}
}

// parseEnvExampleVars 按「大写变量名=」的形状解析模板声明的变量名，忽略空行与注释行。
func parseEnvExampleVars(content string) []string {
	var vars []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := envVarLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if name := m[1]; !seen[name] {
			seen[name] = true
			vars = append(vars, name)
		}
	}
	return vars
}

// readServerGoSources 遍历 root 下的 .go 文件（跳过 _test.go、testdata、vendor），
// 把源码原文拼成一整段返回，供调用方用 strings.Contains 判断变量名是否被代码命中。
func readServerGoSources(t *testing.T, root string) (string, int) {
	t.Helper()
	var builder strings.Builder
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" || entry.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		builder.Write(data)
		builder.WriteString("\n")
		count++
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s 读取 Go 源码失败：%v", root, err)
	}
	return builder.String(), count
}
