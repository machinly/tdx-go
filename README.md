# tdx-go

`tdx-go` 是 `tqcenter.py 1.0.16` 的纯 Go 调用层。它不嵌入 Python，也不通过 Python 子进程转发；真正调用 `TPythClient.dll` 的是独立 64 位 Go worker。

当前包完整登记并测试了 `tq` 类的 73 个公开接口，包括行情、专业数据、客户端动作、公式、订阅和账户交易。Go API 使用 `context.Context`、显式错误和类型化请求；供应商返回中常见的数字字符串会保留原文，避免金额、股本或特殊值被无意转成 `float64`。

## 发布与兼容性

| 项目 | 当前发布 |
| --- | --- |
| Go 模块与 worker | `v1.0.17` |
| 对照源 | `tqcenter.py 1.0.16`（2026-07-24） |
| 对照源 SHA-256 | `db98c64bf7e5ecf082c96dae20256fba61d938443e864c624bacb321f118cf1a` |
| 实测通达信终端 | V7.73 |
| DLL/worker 目标 | Windows amd64，ABI Python version `314` |

Go 模块与 worker 使用独立的语义版本；Go 修复可以增加补丁版本，不表示供应商发布了同名版本。`tdx.Version` 标识 SDK/worker，`tdx.TQCenterVersion` 和 `tdx.TQCenterSHA256` 单独锁定供应商兼容依据，通达信终端版本也单独记录。调用方应分别核验这些字段，不再要求 SDK 版本等于 tqcenter 版本。仓库保留了未经修改的供应商源文件快照：
`reference/tqcenter/1.0.16/tqcenter.py`。测试会重新计算该文件哈希，防止接口依据在不知情的情况下漂移。快照只用于溯源和差异审查，Go 运行时不会导入或执行它。

安装 Go 模块：

```powershell
go get github.com/machinly/tdx-go@v1.0.17
```

Windows worker 可以从 [GitHub Release](https://github.com/machinly/tdx-go/releases/tag/v1.0.17) 下载。发布压缩包包含 `tdx-worker.exe`、README、变更记录和带 Git commit/tree 的 manifest；旁附 `SHA256SUMS`。压缩包不包含 `TPythClient.dll`、账户配置或其他通达信私有运行文件，DLL 仍从本机通达信安装目录加载。

## 连接模型

默认启动 4 个 `tdx-worker.exe`：每个进程只加载一次 DLL、只拥有一个 `run_id`，并且同一时刻只执行一个原生调用。普通只读请求由 `Client` 自动分配；以下有连接内状态的流程会独占一个 worker：

- 公式的“设置数据 → 取数据 → 执行公式”；
- 实时订阅及其取消；
- 账户句柄、资产/委托/持仓以及交易调用。

worker 卡死超过调用截止时间和宽限期后会被终止并自动重建。旧 `Session` 带有槽位和代际信息，不会悄悄迁移到新 `run_id`，因此不会把已经丢失的公式、订阅或账户状态伪装成仍然有效。

建议每个业务进程只创建一个长生命周期 `Client`，不要为每次请求重新连接。默认最多并行执行 4 个 DLL 调用，额外请求进入有界队列；队列和正在执行的请求达到上限后立即返回 `tdx.ErrPoolBusy`。一个 `Session` 会持续占用一个 worker，因此四个固定会话会暂时用满整个池。

```go
config := tdx.DefaultConfig()
config.PoolSize = 4
config.MinReady = 4
config.QueueLimit = 64

client, err := tdx.Open(ctx, config)
if err != nil {
	return err
}
defer client.Close(context.Background())

stats := client.Stats() // 各槽位 PID、run_id、代际、就绪和租用状态
_ = stats
```

启动时 `MinReady` 控制最低可用连接数；运行中某个 worker 崩溃只影响它正在处理的调用，池会在后台按退避策略补回该槽位。对公式、订阅和账户状态，必须显式使用 `Session`；普通无状态查询直接用 `Client` 即可。

## 构建

DLL 是 Windows amd64，因此 worker 必须构建成 64 位：

```powershell
$env:GOARCH = "amd64"
go build -o bin\tdx-worker.exe .\cmd\tdx-worker
Remove-Item Env:GOARCH
.\bin\tdx-worker.exe --version
```

调用方本身可以是 Windows 32 位或 64 位进程，因为 DLL 只在 worker 中加载。默认路径为：

- DLL：`D:\new_tdx64\PYPlugins\TPythClient.dll`
- worker：与调用方可执行文件同目录的 `tdx-worker.exe`
- 连接数：4

## 基本用法

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/machinly/tdx-go/tdx"
)

func main() {
	config := tdx.DefaultConfig()
	config.WorkerPath = `D:\Workspace\tdx-go\bin\tdx-worker.exe`

	client, err := tdx.Open(context.Background(), config)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = client.Close(ctx)
	}()

	info, err := client.StockInfo(
		context.Background(),
		tdx.Instrument("600519.SH"),
		[]tdx.FieldCode{"Name", "J_start", "IsSTGP"},
	)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info)
}
```

日 K 示例：

```go
data, err := client.MarketData(ctx, tdx.MarketDataRequest{
	Instruments: []tdx.Instrument{"600519.SH", "000001.SZ"},
	Fields:      []tdx.FieldCode{"Open", "High", "Low", "Close", "Volume", "Amount"},
	Period:      tdx.PeriodDay,
	End:         time.Now(),
	Count:       20,
	Adjustment:  tdx.AdjustmentNone,
})
```

## 公式目录和固定会话

`tqcenter` 本身有获取可用公式的方法；Go 对应接口是 `Client.Formulas` 和 `Client.FormulaInfo`：

```go
indicators, err := client.Formulas(ctx, tdx.FormulaIndicator)
macd, err := client.FormulaInfo(ctx, tdx.FormulaIndicator, "MACD")
```

四个批量公式入口 `RunFormulaBatch`、`RunIndicatorBatch`、`RunSelectorBatch`、`RunExpertBatch` 同时支持 `Value` 包装和股票对象直接位于 `ErrorId` 同级的结果，返回去掉控制字段后的公式数据。`ErrorId=19` 始终返回 `VendorError`，即使附带部分数据也不作为成功结果交付。

当前机器实测的目录数量是技术指标 241、条件选股 121、专家系统 15。`FormulaLatestFinancial`、`FormulaRealtimeSelection`、`FormulaLogicalSelection` 已按供应商类型号 3、4、5 暴露，但应以目标机器上的实际授权和返回为准。

公式执行序列必须使用同一个 `Session`：

```go
session, err := client.NewSession(ctx)
if err != nil {
	return err
}
defer session.Close()

_, err = session.FormulaSetDataInfo(ctx, tdx.FormulaSetDataInfoRequest{
	Instrument: "600519.SH",
	Period:     tdx.PeriodDay,
	Count:      100,
})
if err != nil {
	return err
}

macdResult, err := session.RunIndicator(ctx, "MACD", "12,26,9", -1)
```

## 安全开关

只读行情和公式默认可用。可能改变客户端、读取账户、提交交易或发送源码的能力默认关闭：

```go
config.Safety.AllowClientWrites = true // 消息、板块、刷新、下载、面板导出等
config.Safety.AllowAccountRead = true  // 当前账户资产、委托、持仓
config.Safety.AllowTrading = true      // 下单、撤单
config.Safety.AllowSourceSend = true   // 向 TQ AI 发送源码
config.Safety.AllowedAccounts = []string{"明确允许的账户名"}
```

开启能力只解除 Go 层保护，不代表调用一定成功；最终仍受客户端登录状态、授权、供应商数据和 DLL 返回约束。测试套件不会自动执行真实下单、真实撤单或真实源码发送。

## 测试

普通测试不需要通达信或 DLL：

```powershell
go test ./...
```

73 个接口均有表驱动契约测试。每个 DLL 接口覆盖成功、供应商错误、坏 JSON、空返回、取消、超时和并发；连接池另测 4 个独立进程、队列上限、崩溃隔离、代际栅栏和自动恢复。

只读真实测试需要先构建 worker：

```powershell
$env:TDX_GO_INTEGRATION = "1"
$env:TDX_GO_WORKER = "D:\Workspace\tdx-go\bin\tdx-worker.exe"
go test ./tdx -run TestReal -count=1 -v
```

仅验证本次批量公式修复可运行 `go test ./tdx -run '^TestRealFormulaBatchResults$' -count=1 -v`。该测试只调用 MACD、市盈率、市净率，对两只股票各读取最近 20 根日线并检查 3 个返回点；目标客户端需要具备这些公式。连接初始化、公式结果和连接关闭均必须成功，整项测试才算通过。

有副作用的真实测试使用独立开关，普通测试和只读真实测试都不会隐式启用它们：

```powershell
# 当前账户只读；测试不打印或保存账户值
$env:TDX_GO_ACCOUNT_INTEGRATION = "1"
go test ./tdx -run TestRealAccountReadsAreRedacted -count=1 -v

# 明确标注的消息/文件/预警/回测输出，以及自动删除的临时用户板块
$env:TDX_GO_REVERSIBLE_INTEGRATION = "1"
go test ./tdx -run TestRealReversibleClientActions -count=1 -v
```

仓库没有任何允许真实交易或真实源码发送的测试开关；这两类能力只在假 driver 上验证成功契约，在真实 DLL 上只验证默认拒绝。

## 维护者打包

正式分发包只从干净、已提交的源码生成。脚本会先执行 Windows amd64 全量测试，再构建 worker、核对版本输出、记录源码 commit/tree 和逐文件哈希，且不会覆盖同名既有输出：

```powershell
pwsh .\scripts\package-release.ps1 -Version v1.0.17 -TDXVersion 7.73 -TQCenterVersion 1.0.16
```

产物位于 `dist/tdx-go-v1.0.17-windows-amd64/`。GitHub 自动生成的源码归档会包含版本化的 `tqcenter.py` 参考快照；Windows 二进制压缩包保持无 Python 运行时依赖。

## 已知供应商边界

- `subscribe_quote` 在当前 Python 源码中引用了未定义变量；Go 版修复了参数编码并直接调用相同 DLL 导出，但仍作为供应商已知问题保留标记。
- `get_zdt_data` 在当前机器实测返回错误内部代码和全零值，Go 版保留接口并显式返回供应商原值，不把它包装成可靠涨跌停数据。
- 交易日历存在已确认的历史缺口，不能作为完整权威历史日历。
- `get_market_snapshot` 是当前单股快照；`subscribe_hq` 的回调只是更新通知；`get_pricevol` 是当前客户端缓存。三者都不是 L2 或历史分时。
- `tqcenter.py` 没有专门的 L2 接口，因此本包没有读取 `l2_data.db`，也没有引入 SQLite/L2 API。`MarketSnapshot` 不宣称是 L2。

完整的 Python 名称、Go 名称、DLL 导出、类型号、并发类别、风险等级和真实测试策略可通过 `tdx.CapabilityCatalog()` 查询。
