package plugins

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	_ "github.com/go-sql-driver/mysql"
)

// testDSN 从环境变量 TEST_DB_DSN 读取，避免把真实密码写进仓库。
func testDSN() string {
	if dsn := os.Getenv("TEST_DB_DSN"); dsn != "" {
		return dsn
	}
	return "root:@tcp(127.0.0.1:3306)/bcdd?charset=utf8mb4&parseTime=True&loc=Local"
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", testDSN())
	if err != nil {
		t.Skipf("MySQL 不可用，跳过集成校验: %v", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Skipf("MySQL 不可用，跳过集成校验: %v", err)
	}
	return db
}

func tctx(db *sql.DB) *agent.ToolContext { return &agent.ToolContext{DB: db} }

// firstNGID 取最早一条 NG 记录 ID。
func firstNGID(t *testing.T, db *sql.DB) (uint, bool) {
	t.Helper()
	var id uint
	err := db.QueryRow("SELECT id FROM detection_records WHERE result = ? AND deleted_at IS NULL ORDER BY id ASC LIMIT 1", "ng").Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false
	}
	if err != nil {
		t.Skipf("查询 NG 记录失败: %v", err)
	}
	return id, id != 0
}

func mustOK(t *testing.T, out any) map[string]any {
	t.Helper()
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("返回类型异常: %T", out)
	}
	if v, _ := m["ok"].(bool); !v {
		t.Fatalf("工具 ok=false: %v", m)
	}
	return m
}

// exec 直通封装：构造 *agent.ToolContext{DB} 并调用真实 executor。
func exec(t *testing.T, db *sql.DB, fn func(*sql.DB, json.RawMessage) (any, error), raw json.RawMessage) map[string]any {
	t.Helper()
	out, err := fn(db, raw)
	if err != nil {
		t.Fatalf("工具执行错误: %v", err)
	}
	return mustOK(t, out)
}

// 三个直通函数：以 agent.ToolContext 调用对应真实 executor，保证被测即所写。
func generateReportViaQC(db *sql.DB, raw json.RawMessage) (any, error) {
	return qualityReportExecutor(tctx(db), raw)
}
func checkComplianceViaQC(db *sql.DB, raw json.RawMessage) (any, error) {
	return sopGuardExecutor(tctx(db), raw)
}
func analyzeImageViaQC(db *sql.DB, raw json.RawMessage) (any, error) {
	return imageVisionExecutor(tctx(db), raw)
}

// rawRecord 构造一条 NG 检测记录，供纯函数(reportQualityScore)测试。
func rawRecord(conf, area float64) *model.DetectionRecord {
	return &model.DetectionRecord{Result: "ng", Confidence: conf, DefectArea: area}
}

// ---------- quality-report 质检报告 ----------

func TestGenerateReport_RealRecord(t *testing.T) {
	db := openTestDB(t)
	id, ok := firstNGID(t, db)
	if !ok {
		t.Skip("无 NG 检测记录")
	}
	raw, _ := json.Marshal(map[string]any{"record_id": id})
	m := exec(t, db, generateReportViaQC, raw)
	if m["report_no"] == "" || m["verdict"] != "ng" {
		t.Errorf("报告编号/判定异常: %v / %v", m["report_no"], m["verdict"])
	}
	if md, _ := m["report_markdown"].(string); md == "" || len(md) < 50 {
		t.Errorf("报告 Markdown 内容过短")
	}
	t.Logf("记录 %d 质检报告: 编号=%v 判定=%v 评分=%v", id, m["report_no"], m["verdict_cn"], m["quality_score"])
}

func TestGenerateReport_NotFound(t *testing.T) {
	db := openTestDB(t)
	raw, _ := json.Marshal(map[string]any{"record_id": 9999999})
	out, err := qualityReportExecutor(tctx(db), raw)
	if err != nil {
		t.Fatalf("不存在的记录不应报错: %v", err)
	}
	if v, _ := out.(map[string]any)["ok"].(bool); v {
		t.Errorf("不存在的记录不应 ok=true")
	}
}

func TestReportQualityScore_WithinRange(t *testing.T) {
	for _, c := range []struct{ conf, area float64 }{
		{0.5, 40}, {0.2, 2}, {0.9, 8}, {0.1, 55}, {0.4, 25},
	} {
		got := reportQualityScore(rawRecord(c.conf, c.area))
		if got < 0 || got > 100 {
			t.Errorf("conf=%.2f area=%.2f 评分越界: %d", c.conf, c.area, got)
		} else {
			t.Logf("conf=%.2f area=%.2f -> score=%d", c.conf, c.area, got)
		}
	}
}

// ---------- sop-guard 合规守门 ----------

func TestSopGuard_RealRecord(t *testing.T) {
	db := openTestDB(t)
	id, ok := firstNGID(t, db)
	if !ok {
		t.Skip("无 NG 检测记录")
	}
	raw, _ := json.Marshal(map[string]any{"record_id": id, "action": "gate"})
	m := exec(t, db, checkComplianceViaQC, raw)

	checks, isList := m["checks"].([]complianceItem)
	if !isList || len(checks) == 0 {
		t.Fatalf("checks 缺失: %v", m["checks"])
	}
	if _, has := m["release_allowed"]; !has {
		t.Errorf("gate 动作应返回 release_allowed")
	}
	for _, c := range checks {
		if c.Status != "PASS" && c.Status != "WARN" && c.Status != "FAIL" {
			t.Errorf("非法状态 %q", c.Status)
		}
		t.Logf("合规项 %s [%s] %s", c.Rule, c.Status, c.Detail)
	}
	t.Logf("总体判定=%v 放行=%v", m["overall_cn"], m["release_verdict"])
}

func TestSopGuard_HighThresholdFailsConfidence(t *testing.T) {
	db := openTestDB(t)
	id, ok := firstNGID(t, db)
	if !ok {
		t.Skip("无 NG 检测记录")
	}
	// 置信度门槛设为 0.99，必然 FAIL 掉 R2
	raw, _ := json.Marshal(map[string]any{"record_id": id, "action": "gate", "confidence_threshold": 0.99})
	m := exec(t, db, checkComplianceViaQC, raw)
	if r, _ := m["release_allowed"].(bool); r {
		t.Errorf("高置信度门槛下不应允许放行")
	}
	t.Logf("高阈值放行裁定=%v", m["release_verdict"])
}

// ---------- image-vision 图像理解 ----------

func TestImageVision_RealRecord(t *testing.T) {
	db := openTestDB(t)
	id, ok := firstNGID(t, db)
	if !ok {
		t.Skip("无 NG 检测记录")
	}
	raw, _ := json.Marshal(map[string]any{"record_id": id})
	m := exec(t, db, analyzeImageViaQC, raw)

	img, isMap := m["image"].(map[string]any)
	if !isMap || img["found"] != true {
		t.Fatalf("应能读取标注图: %v", m["image"])
	}
	w, wh := img["width"].(int64)
	h, hh := img["height"].(int64)
	if !wh || !hh || w <= 0 || h <= 0 {
		t.Errorf("图像尺寸非法: %v", img)
	}
	t.Logf("记录 %d 图像理解: %dx%d aspect=%v format=%v 缺陷=%v 面积=%v%%",
		id, img["width"], img["height"], img["aspect"], img["format"], m["defect_type"], m["defect_area_pct"])
}

// ---------- 纯逻辑单元测试 ----------

func TestStoragePathToLocal(t *testing.T) {
	cases := map[string]string{
		"/mnt/c/Users/a/b/c.png":    `C:\Users\a\b\c.png`,
		"/mnt/d/foo/moe_result.png": `D:\foo\moe_result.png`,
		`C:\already\windows.png`:    `C:\already\windows.png`,
	}
	for in, want := range cases {
		if got := storagePathToLocal(in); got != want {
			t.Errorf("storagePathToLocal(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestParseDefectRegions(t *testing.T) {
	if _, ok := parseDefectRegions(""); ok {
		t.Errorf("空串不应解析成功")
	}
	arr := `[{"x":1,"y":2},{"x":3,"y":4}]`
	if regions, ok := parseDefectRegions(arr); !ok || len(regions) != 2 {
		t.Errorf("数组形态解析失败: %v ok=%v", regions, ok)
	}
	obj := `{"regions":[{"x":1},{"x":2},{"x":3}]}`
	if regions, ok := parseDefectRegions(obj); !ok || len(regions) != 3 {
		t.Errorf("对象形态解析失败: %v ok=%v", regions, ok)
	}
}

// ---------- 内核注册/工具暴露校验 ----------

func TestKernelExposesPluginTools(t *testing.T) {
	k := agent.New(nil, nil)
	for _, p := range []agent.Plugin{CoreChat{}, DefectContext{}, DetectionStats{}, QualityReport{}, SopGuard{}, ImageVision{}} {
		if err := k.RegisterPlugin(p); err != nil {
			t.Fatalf("注册插件失败: %v", err)
		}
	}
	if err := k.Boot(); err != nil {
		t.Fatalf("Boot 失败: %v", err)
	}
	want := map[string]bool{
		"generate_report":      false,
		"check_compliance":     false,
		"analyze_result_image": false,
	}
	for _, name := range k.Tools().Names() {
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	for tool, registered := range want {
		if !registered {
			t.Errorf("工具 %s 未在内核注册表中暴露", tool)
		}
	}
}

// ---------- quality-report 导出（Word/Markdown 文件） ----------

// TestExportReport_DocxGenerated 真实调用 export_report 生成 .docx，
// 校验文件是合法 OOXML zip 包，且包含文档必需的 [Content_Types].xml。
func TestExportReport_DocxGenerated(t *testing.T) {
	db := openTestDB(t)
	id, ok := firstNGID(t, db)
	if !ok {
		t.Skip("无 NG 检测记录")
	}
	dir := t.TempDir()
	c := tctx(db)
	c.ReportDir = dir

	raw, _ := json.Marshal(map[string]any{"record_id": id, "format": "docx", "include_suggestion": true})
	m := exec(t, db, func(d *sql.DB, raw json.RawMessage) (any, error) {
		return exportReportExecutor(c, raw)
	}, raw)

	fileURL, _ := m["file_url"].(string)
	if !strings.HasPrefix(fileURL, "/reports/") || !strings.HasSuffix(fileURL, ".docx") {
		t.Fatalf("file_url 非法: %v", m)
	}
	p := filepath.Join(dir, filepath.Base(fileURL))

	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatalf("docx 不是合法 zip 包: %v", err)
	}
	defer zr.Close()
	need := map[string]bool{
		"[Content_Types].xml":          false,
		"word/document.xml":            false,
		"word/_rels/document.xml.rels": false,
		"word/styles.xml":              false,
	}
	for _, f := range zr.File {
		if _, ok := need[f.Name]; ok {
			need[f.Name] = true
		}
	}
	for name, present := range need {
		if !present {
			t.Errorf("docx 缺少部件 %s", name)
		}
	}
	t.Logf("导出成功: %s", m["file_name"])
}
