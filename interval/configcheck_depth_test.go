package interval

import (
	"runtime"
	"strings"
	"testing"
)

// 深层嵌套配置的检查：检查期间分配的内存要与配置大小成线性，
// 被拒绝时错误文本仍给出完整路径。

const (
	deepLevels = 9000
	// 每份配置的内存上限是输入字节数的这个倍数
	allocPerInputByte = 50
)

var deepKey = "node-a-" + strings.Repeat("k", 93)

// deepObjectChain 返回 route.example 下的单链对象：每层只有一个长键，
// 最内层是 inner。path 是最内层对象在整份配置里的路径。
func deepObjectChain(levels int, inner string) (body, path string) {
	var b strings.Builder
	b.WriteString(`{"route": {"final": "direct", "example": `)
	for i := 0; i < levels; i++ {
		b.WriteString(`{"` + deepKey + `": `)
	}
	b.WriteString(inner)
	b.WriteString(strings.Repeat("}", levels))
	b.WriteString(`}}`)
	path = "route.example" + strings.Repeat("."+deepKey, levels)
	return b.String(), path
}

// deepArrayChain 返回 route.example 下的单链数组：每层是 ["<长字符串>", 下一层]，
// 最内层是 inner。path 是最内层值在整份配置里的路径。
func deepArrayChain(levels int, inner string) (body, path string) {
	var b strings.Builder
	b.WriteString(`{"route": {"final": "direct", "example": `)
	for i := 0; i < levels; i++ {
		b.WriteString(`["` + deepKey + `", `)
	}
	b.WriteString(inner)
	b.WriteString(strings.Repeat("]", levels))
	b.WriteString(`}}`)
	path = "route.example" + strings.Repeat("[1]", levels)
	return b.String(), path
}

// checkAllocLinear 检查 body，返回错误；检查期间分配的内存超过输入的线性上限时测试失败
func checkAllocLinear(t *testing.T, body string) error {
	t.Helper()
	path := writeConfig(t, []byte(body))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := loadCheckedConfig(path)
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	limit := uint64(len(body)) * allocPerInputByte
	if allocated > limit {
		t.Fatalf("检查 %d 字节的配置分配了 %d 字节，超过线性上限 %d 字节", len(body), allocated, limit)
	}
	return err
}

func expectErrorText(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("应拒绝这份配置（期望错误含 %.200q）", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("错误文本不对：期望含 %.200q…（%d 字节），实际 %.200q…（%d 字节）",
			want, len(want), err.Error(), len(err.Error()))
	}
}

func TestDepthObjectChainAllocLinear(t *testing.T) {
	body, _ := deepObjectChain(deepLevels, `{"server": "example.com"}`)
	if err := checkAllocLinear(t, body); err != nil {
		t.Fatalf("深层但合法的配置应放行: %v", err)
	}
}

func TestDepthArrayChainAllocLinear(t *testing.T) {
	body, _ := deepArrayChain(deepLevels, `{"server": "example.com"}`)
	if err := checkAllocLinear(t, body); err != nil {
		t.Fatalf("深层但合法的配置应放行: %v", err)
	}
}

func TestDepthNetnsErrorPath(t *testing.T) {
	t.Run("深层对象", func(t *testing.T) {
		body, path := deepObjectChain(deepLevels, `{"netns": "example"}`)
		expectErrorText(t, checkAllocLinear(t, body), path+".netns is not allowed")
	})
	t.Run("深层数组", func(t *testing.T) {
		body, path := deepArrayChain(deepLevels, `{"netns": "example"}`)
		expectErrorText(t, checkAllocLinear(t, body), path+".netns is not allowed")
	})
	t.Run("浅层", func(t *testing.T) {
		_, err := loadCheckedConfig(writeConfig(t, withChange(t, func(cfg map[string]any) {
			listItem(section(cfg, "dns"), "servers", 0)["netns"] = "example"
		})))
		expectErrorText(t, err, "sing-box config rejected: dns.servers[0].netns is not allowed")
	})
}

func TestDepthFoldConflictErrorPath(t *testing.T) {
	t.Run("深层对象", func(t *testing.T) {
		body, path := deepObjectChain(deepLevels, `{"final": "direct", "Final": "node-a"}`)
		expectErrorText(t, checkAllocLinear(t, body), path+`.final: duplicate key "Final" and "final"`)
	})
	t.Run("深层数组", func(t *testing.T) {
		body, path := deepArrayChain(deepLevels, `{"final": "direct", "Final": "node-a"}`)
		expectErrorText(t, checkAllocLinear(t, body), path+`.final: duplicate key "Final" and "final"`)
	})
	t.Run("浅层", func(t *testing.T) {
		_, err := loadCheckedConfig(writeConfig(t, withChange(t, func(cfg map[string]any) {
			section(cfg, "route")["Final"] = "direct"
		})))
		expectErrorText(t, err, `sing-box config rejected: route.final: duplicate key "Final" and "final"`)
	})
}

// fullPathDepth 按运行时的切片扩容规则，找一个大于 min 的路径长度：
// 逐个追加到这个长度时切片恰好装满，再追加就要整段复制
func fullPathDepth(min int) int {
	var s []pathElem
	for {
		if len(s) > min && len(s) == cap(s) {
			return len(s)
		}
		s = append(s, pathElem{})
	}
}

// 深层下的宽数组：每个元素都在同一深度追加一级路径，
// 路径在这一层恰好装满时也不能为每个元素复制整条路径
func TestDepthWideArrayAtFullPathAllocLinear(t *testing.T) {
	// 路径前两级是 route.example
	levels := fullPathDepth(1000) - 2
	items := strings.TrimSuffix(strings.Repeat("0,", 5000), ",")
	body, _ := deepObjectChain(levels, "["+items+"]")
	if err := checkAllocLinear(t, body); err != nil {
		t.Fatalf("深层但合法的配置应放行: %v", err)
	}
}
