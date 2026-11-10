package plugins

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/model"
	"gorm.io/gorm"
)

// 报告导出支持的文件后缀
var reportFormats = map[string]string{
	"docx": "docx",
	"md":   "md",
	"xlsx": "xlsx",
}

// exportReportExecutor 工具执行：按检测记录生成可下载的质检报告文件（docx / md）。
// 返回文件的下载 URL 与绝对路径，供模型向用户展示下载入口。
func exportReportExecutor(tctx *agent.ToolContext, args json.RawMessage) (any, error) {
	var req struct {
		RecordID          uint   `json:"record_id"`
		Format            string `json:"format"` // docx / md，默认 docx
		IncludeSuggestion bool   `json:"include_suggestion"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	if req.RecordID == 0 {
		return map[string]any{"ok": false, "message": "缺少 record_id"}, nil
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "docx"
	}
	ext, ok := reportFormats[format]
	if !ok {
		return map[string]any{"ok": false, "message": fmt.Sprintf("不支持的导出格式 %q（支持 docx / xlsx / md）", req.Format)}, nil
	}
	if tctx.DB == nil {
		return map[string]any{"ok": false, "message": "数据库未连接"}, nil
	}
	var rec model.DetectionRecord
	if err := tctx.DB.First(&rec, req.RecordID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return map[string]any{"ok": false, "message": fmt.Sprintf("未找到检测记录 %d", req.RecordID)}, nil
		}
		return nil, err
	}

	report := buildReport(&rec, req.IncludeSuggestion)

	dir := strings.TrimSpace(tctx.ReportDir)
	if dir == "" {
		return map[string]any{"ok": false, "message": "报告目录未配置"}, nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("创建报告目录失败: %w", err)
	}

	fileName := fmt.Sprintf("%s_%d.%s", report.ReportNo, time.Now().Unix(), ext)
	filePath := filepath.Join(dir, fileName)

	if ext == "docx" {
		if err := writeDocx(report.Markdown, filePath); err != nil {
			return nil, fmt.Errorf("生成 Word 报告失败: %w", err)
		}
	} else if ext == "xlsx" {
		if err := writeXlsx(buildReportRows(&rec, report, req.IncludeSuggestion), filePath); err != nil {
			return nil, fmt.Errorf("生成 Excel 报告失败: %w", err)
		}
	} else {
		if err := os.WriteFile(filePath, []byte(report.Markdown), 0644); err != nil {
			return nil, fmt.Errorf("写入报告失败: %w", err)
		}
	}

	return map[string]any{
		"ok":         true,
		"record_id":  rec.ID,
		"report_no":  report.ReportNo,
		"format":     ext,
		"file_name":  fileName,
		"file_url":   "/reports/" + fileName,
		"file_path":  filePath,
		"downloaded": false,
	}, nil
}

// buildReportRows 把检测记录 + 结构化报告整理为 Excel 行数据（键值对逐行排布）。
func buildReportRows(rec *model.DetectionRecord, report *qcReport, includeSuggestion bool) [][]string {
	rows := [][]string{
		{"BCDD 检测质检报告", ""},
		{"报告编号", report.ReportNo},
		{"检测时间", rec.CreatedAt.Format("2006-01-02 15:04:05")},
		{"检测模式", rec.BladeType},
		{"刀片编号", rec.BladeID},
		{"判定结论", report.VerdictCN},
		{"质量评分", fmt.Sprintf("%d / 100", report.QualityScore)},
		{"", ""},
		{"缺陷明细", ""},
	}
	if rec.Result == "ng" {
		rows = append(rows,
			[]string{"缺陷类型", defectTypeCN(rec.DefectType)},
			[]string{"置信度", fmt.Sprintf("%.2f%%", rec.Confidence*100)},
			[]string{"缺陷面积占比", fmt.Sprintf("%.2f%%", rec.DefectArea)},
		)
	} else {
		rows = append(rows, []string{"缺陷类型", "未检出明显缺陷"})
	}
	if desc := strings.TrimSpace(rec.Description); desc != "" {
		rows = append(rows, []string{"检测描述", desc})
	}
	if includeSuggestion {
		rows = append(rows, []string{"", ""}, []string{"质量建议", ""})
		if rec.Result == "ng" {
			rows = append(rows, []string{"改进建议", reportSuggestion(rec)})
		} else {
			rows = append(rows, []string{"改进建议", "当前产品判定合格，建议保持现有工艺并适时开展巡检确认。"})
		}
	}
	return rows
}

// ---------- .xlsx 生成（仅标准库 archive/zip + 手写 OOXML） ----------

// writeXlsx 把行数据写为最小可用的 Excel(.xlsx) 文件：
// zip 内含 [Content_Types].xml / _rels/.rels / xl/workbook.xml / xl/_rels/workbook.xml.rels /
// xl/worksheets/sheet1.xml，单元格全部用 inlineStr 免共享字符串表。中文 UTF-8 直写，Excel/WPS 均可打开。
func writeXlsx(rows [][]string, outPath string) error {
	var sheet bytes.Buffer
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i, row := range rows {
		sheet.WriteString(`<row r="` + itoa(i+1) + `">`)
		for j, cell := range row {
			// 列号 A..Z（报告列数远小于 26，够用）
			ref := string(rune('A'+j)) + itoa(i+1)
			sheet.WriteString(`<c r="` + ref + `" t="inlineStr"><is><t xml:space="preserve">` + escapeXML(cell) + `</t></is></c>`)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	contentTypes := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`)

	rels := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`)

	workbook := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="质检报告" sheetId="1" r:id="rId1"/></sheets>
</workbook>`)

	workbookRels := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`)

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	// OOXML 规范要求 [Content_Types].xml 为第一个条目
	for name, data := range map[string][]byte{
		"[Content_Types].xml":         contentTypes,
		"_rels/.rels":                 rels,
		"xl/workbook.xml":             workbook,
		"xl/_rels/workbook.xml.rels":  workbookRels,
		"xl/worksheets/sheet1.xml":    sheet.Bytes(),
	} {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// itoa 轻量整数转字符串（避免仅为行号引入 strconv 的多处调用噪音）。
func itoa(n int) string {
	return fmt.Sprintf("%d", n)
}

// ---------- .docx 生成（仅标准库 encoding/zip + 手写 OOXML） ----------

// writeDocx 把一段 Markdown 质检报告渲染为最小可用的 Word(.docx) 文件。
// 支持标题(#/##)、无序列表(-)、行内加粗(**…**)、普通段落。中文经 UTF-8 直接写入，Word/WPS 均可正确打开。
func writeDocx(markdown, outPath string) error {
	var docBuf bytes.Buffer
	docBuf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	docBuf.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	docBuf.WriteString(`<w:body>`)

	for _, line := range strings.Split(markdown, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		appendParagraph(&docBuf, line)
	}

	docBuf.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>`)
	docBuf.WriteString(`</w:body></w:document>`)

	contentTypes := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`)

	rels := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`)

	wordRels := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`)

	styles := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:pPr><w:jc w:val="center"/></w:pPr><w:rPr><w:rFonts w:ascii="Microsoft YaHei" w:eastAsia="微软雅黑"/><w:b/><w:sz w:val="44"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="Heading 1"/><w:rPr><w:rFonts w:ascii="Microsoft YaHei" w:eastAsia="微软雅黑"/><w:b/><w:sz w:val="32"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="Heading 2"/><w:rPr><w:rFonts w:ascii="Microsoft YaHei" w:eastAsia="微软雅黑"/><w:b/><w:sz w:val="28"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Normal"><w:name w:val="Normal"/><w:rPr><w:rFonts w:ascii="Microsoft YaHei" w:eastAsia="微软雅黑"/><w:sz w:val="24"/></w:rPr></w:style>
</w:styles>`)

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	// OOXML 规范要求 [Content_Types].xml 为第一个条目
	for name, data := range map[string][]byte{
		"[Content_Types].xml":          contentTypes,
		"_rels/.rels":                  rels,
		"word/document.xml":            docBuf.Bytes(),
		"word/_rels/document.xml.rels": wordRels,
		"word/styles.xml":              styles,
	} {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// appendParagraph 把一行 Markdown 追加为一个 Word 段落；自动识别标题/列表/行内加粗。
func appendParagraph(b *bytes.Buffer, line string) {
	styleID := "Normal"

	switch {
	case strings.HasPrefix(line, "# "):
		styleID = "Title"
		line = strings.TrimPrefix(line, "# ")
	case strings.HasPrefix(line, "## "):
		styleID = "Heading1"
		line = strings.TrimPrefix(line, "## ")
	case strings.HasPrefix(line, "### "):
		styleID = "Heading2"
		line = strings.TrimPrefix(line, "### ")
	case strings.HasPrefix(line, "- "):
		// 无序列表：以 "• " 前缀渲染为普通段落
		line = "• " + strings.TrimPrefix(line, "- ")
	}

	b.WriteString(`<w:p><w:pPr><w:pStyle w:val="` + styleID + `"/>`)
	if styleID == "Normal" {
		b.WriteString(`</w:pPr>`)
	} else {
		b.WriteString(`</w:pPr>`)
	}
	b.WriteString(renderInlineRuns(line))
	b.WriteString(`</w:p>`)
}

// renderInlineRuns 把行内 `**粗体**` 转成粗体 run，其余为普通 run。
func renderInlineRuns(text string) string {
	var out strings.Builder
	rest := text
	// 头部的加粗 ```**...**```
	for {
		open := strings.Index(rest, "**")
		if open < 0 {
			out.WriteString(run(rest, false))
			break
		}
		out.WriteString(run(rest[:open], false))
		rest = rest[open+2:]
		closeIdx := strings.Index(rest, "**")
		if closeIdx < 0 {
			out.WriteString(run(rest, true))
			break
		}
		out.WriteString(run(rest[:closeIdx], true))
		rest = rest[closeIdx+2:]
	}
	return out.String()
}

func run(text string, bold bool) string {
	if text == "" {
		return ""
	}
	esc := escapeXML(text)
	if bold {
		return `<w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">` + esc + `</w:t></w:r>`
	}
	return `<w:r><w:t xml:space="preserve">` + esc + `</w:t></w:r>`
}

func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
