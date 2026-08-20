package tdx

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

type SeriesTable struct {
	Dates   []time.Time
	Columns []string
	Values  [][]Decimal
}

// NormalizeSeries is the Go equivalent of tq.price_df: it selects one field,
// sorts dates, and fills missing values forward then backward per column.
func NormalizeSeries(source map[string]SeriesTable, priceField string, columnNames []string) (SeriesTable, error) {
	if len(source) == 0 {
		return SeriesTable{}, &ValidationError{Field: "source", Message: "must not be empty"}
	}
	table, exists := source[priceField]
	if !exists {
		return SeriesTable{}, &ValidationError{Field: "priceField", Message: fmt.Sprintf("%q is not present", priceField)}
	}
	if len(table.Dates) != len(table.Values) {
		return SeriesTable{}, &ValidationError{Field: "values", Message: "row count does not match dates"}
	}
	width := len(table.Columns)
	for index, row := range table.Values {
		if len(row) != width {
			return SeriesTable{}, &ValidationError{Field: fmt.Sprintf("values[%d]", index), Message: "column count mismatch"}
		}
	}
	order := make([]int, len(table.Dates))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(left, right int) bool { return table.Dates[order[left]].Before(table.Dates[order[right]]) })
	result := SeriesTable{Dates: make([]time.Time, len(order)), Columns: append([]string(nil), table.Columns...), Values: make([][]Decimal, len(order))}
	for output, input := range order {
		result.Dates[output] = table.Dates[input]
		result.Values[output] = append([]Decimal(nil), table.Values[input]...)
	}
	for column := range width {
		last := Decimal{}
		for row := range result.Values {
			if !result.Values[row][column].Valid && last.Valid {
				result.Values[row][column] = last
			}
			if result.Values[row][column].Valid {
				last = result.Values[row][column]
			}
		}
		next := Decimal{}
		for row := len(result.Values) - 1; row >= 0; row-- {
			if !result.Values[row][column].Valid && next.Valid {
				result.Values[row][column] = next
			}
			if result.Values[row][column].Valid {
				next = result.Values[row][column]
			}
		}
	}
	if columnNames != nil {
		if len(columnNames) != width {
			return SeriesTable{}, &ValidationError{Field: "columnNames", Message: fmt.Sprintf("has %d names, need %d", len(columnNames), width)}
		}
		result.Columns = append([]string(nil), columnNames...)
	}
	return result, nil
}

type ExportDirection string

const (
	ExportVertical   ExportDirection = "vertical"
	ExportHorizontal ExportDirection = "horizontal"
)

type ExportTable struct {
	Columns []string
	Rows    [][]any
}

type ExportTablesRequest struct {
	RootDir       string
	Tables        []ExportTable
	SPName        string
	XMLFilename   string
	JSONFilenames []string
	Direction     ExportDirection
	Heights       []float64
	TableNames    []string
	RunAt         time.Time
}

type ExportedFiles struct {
	XML  string
	JSON []string
	SP   string
}

func (client *Client) ExportTables(ctx context.Context, request ExportTablesRequest) (ExportedFiles, error) {
	if client == nil || client.closed.Load() {
		return ExportedFiles{}, ErrClosed
	}
	descriptor, _ := Capability(CapabilityPrintToTDX)
	if err := client.checkSafety(descriptor, ""); err != nil {
		return ExportedFiles{}, err
	}
	if err := validateExportRequest(request); err != nil {
		return ExportedFiles{}, err
	}
	client.installationMu.Lock()
	defer client.installationMu.Unlock()
	if err := ctx.Err(); err != nil {
		return ExportedFiles{}, err
	}
	runAt := request.RunAt
	if runAt.IsZero() {
		runAt = time.Now()
	}
	titles := exportTitles(request)
	xmlPayload := buildPanelXML(request, titles, runAt)
	spPayload := buildPanelSP(request, runAt)
	gbkXML, err := encodeGBK(xmlPayload)
	if err != nil {
		return ExportedFiles{}, err
	}
	gbkSP, err := encodeGBK(spPayload)
	if err != nil {
		return ExportedFiles{}, err
	}

	jsonDir := filepath.Join(request.RootDir, "T0002", "cloud_cache", "list")
	xmlDir := filepath.Join(request.RootDir, "T0002", "cloud_cfg")
	spDir := filepath.Join(request.RootDir, "T0002", "pad")
	for _, directory := range []string{jsonDir, xmlDir, spDir} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return ExportedFiles{}, err
		}
	}
	result := ExportedFiles{XML: filepath.Join(xmlDir, request.XMLFilename), JSON: make([]string, len(request.Tables))}
	spName := request.SPName
	if spName == "" {
		spName = "python"
	}
	result.SP = filepath.Join(spDir, spName+".sp")
	for index, table := range request.Tables {
		if err := ctx.Err(); err != nil {
			return ExportedFiles{}, err
		}
		payload, err := buildPanelJSON(table, index)
		if err != nil {
			return ExportedFiles{}, err
		}
		result.JSON[index] = filepath.Join(jsonDir, request.JSONFilenames[index])
		if err := atomicWrite(result.JSON[index], payload); err != nil {
			return ExportedFiles{}, err
		}
	}
	if err := atomicWrite(result.XML, gbkXML); err != nil {
		return ExportedFiles{}, err
	}
	if err := atomicWrite(result.SP, gbkSP); err != nil {
		return ExportedFiles{}, err
	}
	return result, nil
}

func validateExportRequest(request ExportTablesRequest) error {
	if err := validateNonEmpty("rootDir", request.RootDir); err != nil {
		return err
	}
	if len(request.Tables) == 0 {
		return &ValidationError{Field: "tables", Message: "must not be empty"}
	}
	if len(request.JSONFilenames) != len(request.Tables) {
		return &ValidationError{Field: "jsonFilenames", Message: "count must match tables"}
	}
	if len(request.TableNames) != 0 && len(request.TableNames) != len(request.Tables) {
		return &ValidationError{Field: "tableNames", Message: "count must match tables"}
	}
	if len(request.Heights) != 0 && len(request.Heights) != len(request.Tables) {
		return &ValidationError{Field: "heights", Message: "count must match tables"}
	}
	if request.Direction != "" && request.Direction != ExportVertical && request.Direction != ExportHorizontal {
		return &ValidationError{Field: "direction", Message: "must be vertical or horizontal"}
	}
	if !safeFilename(request.XMLFilename) {
		return &ValidationError{Field: "xmlFilename", Message: "must be a base filename"}
	}
	for index, name := range request.JSONFilenames {
		if !safeFilename(name) {
			return &ValidationError{Field: fmt.Sprintf("jsonFilenames[%d]", index), Message: "must be a base filename"}
		}
	}
	if request.SPName != "" && (!safeFilename(request.SPName) || filepath.Ext(request.SPName) != "") {
		return &ValidationError{Field: "spName", Message: "must be a base name without extension"}
	}
	for tableIndex, table := range request.Tables {
		if len(table.Columns) < 1 {
			return &ValidationError{Field: fmt.Sprintf("tables[%d].columns", tableIndex), Message: "must not be empty"}
		}
		for rowIndex, row := range table.Rows {
			if len(row) != len(table.Columns) {
				return &ValidationError{Field: fmt.Sprintf("tables[%d].rows[%d]", tableIndex, rowIndex), Message: "column count mismatch"}
			}
		}
	}
	return nil
}

func safeFilename(name string) bool {
	return name != "" && name == filepath.Base(name) && name != "." && name != ".."
}

func exportTitles(request ExportTablesRequest) []string {
	titles := make([]string, len(request.Tables))
	for index := range titles {
		if len(request.TableNames) > 0 && strings.TrimSpace(request.TableNames[index]) != "" {
			titles[index] = strings.TrimSpace(request.TableNames[index])
		} else {
			titles[index] = strings.TrimSuffix(request.JSONFilenames[index], filepath.Ext(request.JSONFilenames[index]))
		}
	}
	return titles
}

func xmlText(value string) string {
	var buffer bytes.Buffer
	_ = xml.EscapeText(&buffer, []byte(value))
	return buffer.String()
}

func buildPanelXML(request ExportTablesRequest, titles []string, runAt time.Time) []byte {
	hdirection := "true"
	if request.Direction == ExportHorizontal {
		hdirection = "false"
	}
	var output strings.Builder
	output.WriteString("<?xml version=\"1.0\" encoding=\"gbk\" ?>\n<root><table X=\"0\" Y=\"0\" width=\"1\" height=\"1\" isleaf=\"false\" hdirection=\"true\"><table X=\"0\" Y=\"0\" width=\"1\" height=\"1\" isleaf=\"true\" hdirection=\"true\" name=\"branchpanel\"><branchpanel hdirection=\"")
	output.WriteString(hdirection)
	output.WriteString("\">\n")
	tableID := 1
	for index, table := range request.Tables {
		condID := tableID
		gridID := tableID + 1
		tableID += 2
		height := 0.0
		if len(request.Heights) > 0 {
			height = request.Heights[index]
		} else if index < len(request.Tables)-1 {
			height = 1.0 / float64(len(request.Tables))
		}
		fmt.Fprintf(&output, `<table X="0" Y="-1" width="1" height="36" isleaf="true" id="%d" name="condpanel"><condpanel><ctrls rowcount="1" frameline="10"><ctrl rowindex="0" index="1" text="%s" type="static" hoffset="10" align="L" width="120" fontsize="-14"></ctrl><ctrl rowindex="0" index="2" text="运行时间：%s" type="static" hoffset="10" align="L" width="200" fontsize="-14"></ctrl><ctrl rowindex="0" index="97" text="导出" type="button" hoffset="5" align="R" width="50" bindparam="$M_EXP" fontsize="-14"></ctrl><ctrl rowindex="0" index="98" text="刷新" type="button" hoffset="5" align="R" width="50" bindparam="IDOK" fontsize="-14"></ctrl><ctrl rowindex="0" index="99" text="" type="statnote" hoffset="5" align="R" width="80" fontsize="-14"><statnote format="共%%d条"/></ctrl></ctrls></condpanel></table>`, condID, xmlText(titles[index]), runAt.Format("2006-01-02 15:04:05"))
		fmt.Fprintf(&output, `<table X="0" Y="-1" width="1" height="%s" isleaf="true" id="%d" name="gridctrl"><gridctrl><gridcols fixednum="1" rowchgmsg="true" postslave="true" showtip="1" defsort="date" expandfull="1">`, strconv.FormatFloat(height, 'f', -1, 64), gridID)
		for columnIndex, column := range table.Columns[1:] {
			fmt.Fprintf(&output, `<gridcol name="code_g%d_t1_%d" caption="%s" visible="true" filter="true" align="R" headalign="R" width="120" datatype="S"/>`, index+1, columnIndex+1, xmlText(column))
		}
		fmt.Fprintf(&output, `</gridcols><datasource reqformat="11" condid="%d" name="" body="list/%s"/></gridctrl></table>`, condID, xmlText(request.JSONFilenames[index]))
	}
	output.WriteString("</branchpanel></table></table></root>")
	return []byte(output.String())
}

func buildPanelJSON(table ExportTable, group int) ([]byte, error) {
	header := make([]string, len(table.Columns))
	header[0] = "date"
	for index := 1; index < len(header); index++ {
		header[index] = fmt.Sprintf("code_g%d_t1_%d", group+1, index)
	}
	rows := make([][]any, len(table.Rows))
	for rowIndex, row := range table.Rows {
		rows[rowIndex] = append([]any(nil), row...)
		switch value := rows[rowIndex][0].(type) {
		case time.Time:
			rows[rowIndex][0] = value.Format("2006-01-02")
		}
	}
	return json.MarshalIndent([]any{map[string]any{"colheader": header, "data": rows}}, "", "  ")
}

func buildPanelSP(request ExportTablesRequest, runAt time.Time) []byte {
	name := request.SPName
	return []byte(fmt.Sprintf(`[DEAFULTGP]
Name=%s
ShowName=
CmdNum=2
UnitNum=1
KeyGuyToExtern=0
ForceUseDS=0
PadMaxCx=0
PadMaxCy=0
PadHelpStr=运行时间：%s
PadHelpUrl=
HasProcessBtn=0
UnSizeMode=0
HQGridNoCode=0
crTipWord=0
FixedSwitchMode=0
AutoFitMode=0
UserPadFlag=0
RelType=0
RelType2=0
RelType1For2=0
RelType2For1=0
CTPGroupType=0
AutoSize=0
HideAreaByUnitStr=
GPSetCode_Code1=1_688318.SH

[STEP0]
SplitWhich=-1
UnitStr=BigData终端组件
UnitStr_Long=
UnitDesc=运行时间：%s
UnitGlStr=
UnitInClass1=
UnitType=ZDBIGDATA_UNIT
UnitStyle=ZST_BIG
HowToSplit=0
SplitRatio=100.0000
ShowGpNo=1
IsLocked=0
Fixed_Width=0
Fixed_Height=0
Hided_Width=0
Hided_Height=0
IsCurrent=1
OneCanShowSwitch=0
ShowRefreshBtn=0
SwitchBarPos=1
SwitchBarScheme=2
CollapseFlag=0
FoldArrowFlag=0
CfgName=%s
`, name, runAt.Format("2006-01-02 15:04:05"), runAt.Format("2006-01-02 15:04:05"), strings.TrimSuffix(request.XMLFilename, filepath.Ext(request.XMLFilename))))
}

func encodeGBK(payload []byte) ([]byte, error) {
	result, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), payload)
	if err != nil {
		return nil, fmt.Errorf("encode GBK: %w", err)
	}
	return result, nil
}

func atomicWrite(target string, payload []byte) error {
	directory := filepath.Dir(target)
	temporary, err := os.CreateTemp(directory, ".tdx-go-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(temporaryPath)
		}
	}()
	if _, err := temporary.Write(payload); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		if err := os.Remove(target); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(temporaryPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
