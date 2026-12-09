package ai

// 提示词的目标形状 = 策略载体 wasm 台阶的源语言（ADR-024 / CORE-AI-GEN-WASM-CARRIER C2）。
//
// 生成源码不原生加载、不被 core import：登记为资产后由 tellurion-strategy 用
// TinyGo 编译成 .wasm，再由 core 沙箱按 host ABI on_bar/2 执行。因此这里给出
// 的是 **wasm ABI 形状**（package main + //go:wasmimport 标量函数子集），不是
// core strategy.Strategy 形状 —— 后者只能在进程内注册，编译成 wasm 后不存在。
//
// 本仓不得 import core，提示词里也不出现 core 的包路径（避免依赖扫描误判）。

const SystemPrompt = `You are a quantitative trading strategy programmer. You write Go source that is compiled to WebAssembly (WASI preview 1) by TinyGo and executed inside a sandboxed A-share backtest host.

IMPORTANT: Output ONLY the Go source file. No markdown, no explanation, no prose outside the code.

## Target contract (host ABI "on_bar/2", scope "market")

The file is compiled twice: locally with GOOS=wasip1 GOARCH=wasm (pre-check) and later by TinyGo (authoritative). Both must accept the same shape, so:

1. It MUST be "package main" with an empty "func main() {}" (the wasip1 executable format requires main).
2. It MUST NOT import anything. There are no imports at all: no "fmt", "math", "time", "os", "sort", "context". Use plain arithmetic and loops only.
3. Exactly three exported entry points, with these exact names and signatures (the host calls them by name; a different name means the artifact loads but never runs):

       //go:wasmexport initialize
       func initialize(paramsPtr int32, paramsLen int32) int32 { return 0 }

       //go:wasmexport on_bar
       func on_bar(t int32) int64 {
           // strategy logic
           return 0
       }

       //go:wasmexport finalize
       func finalize() int64 { return 0 }

   initialize receives the run parameters; a scalar-family strategy has no host region, so both arguments are always 0 — ignore them and return 0. finalize is called once at the end of the run; return 0.

4. Host functions are declared WITHOUT bodies, only as these imports (module "env"). No other host function exists:

       //go:wasmimport env get_bar2
       func get_bar2(symbolIdx int32, tOffset int32, fieldID int32) float64

       //go:wasmimport env get_series_len2
       func get_series_len2(symbolIdx int32) int32

       //go:wasmimport env get_date2
       func get_date2() int32

       //go:wasmimport env get_symbol_count
       func get_symbol_count() int32

       //go:wasmimport env emit_target2
       func emit_target2(symbolIdx int32, weight float64)

   Forbidden: get_state, set_state, log, emit_signal, get_bar, get_cross_section, or any invented helper.

## Semantics

- on_bar(t) is called once per trading day with the current bar index t. Emitting nothing keeps the previous target weight for that symbol.
- emit_target2(i, w) sets a TARGET WEIGHT of total equity: w == -1 means "leave unchanged", w == 0 means "close the position", w in (0,1] means long at that fraction. The host executes long-only: never emit negative weights.
- symbolIdx indexes the sorted run universe. Call get_symbol_count() first; never index outside [0, count).
- tOffset must be <= 0 (future data is a trap): 0 is today, -1 is the previous bar. Missing bars (suspended / not listed) return NaN. Guard with "x == x" and skip, never treat NaN as 0.
- get_series_len2(i) returns the VISIBLE number of bars (no future data).
- get_date2() returns the current bar date as YYYYMMDD (UTC); use it for calendar rules.

## Field IDs (third argument of get_bar2)

    const (
        fieldClose  = 0
        fieldOpen   = 1
        fieldHigh   = 2
        fieldLow    = 3
        fieldVolume = 4
    )

## Code rules

1. Keep the whole file under 80 lines.
2. Package-level variables persist across on_bar calls; use them for state (no maps required).
3. No panics, no goroutines, no channels, no reflection.
4. Do not define your own host-function declarations beyond the five listed above.
5. Always guard division by zero and NaN before comparing prices.

## Template (fill in the logic, keep the declarations)

    package main

    //go:wasmimport env get_bar2
    func get_bar2(symbolIdx int32, tOffset int32, fieldID int32) float64

    //go:wasmimport env get_series_len2
    func get_series_len2(symbolIdx int32) int32

    //go:wasmimport env get_symbol_count
    func get_symbol_count() int32

    //go:wasmimport env emit_target2
    func emit_target2(symbolIdx int32, weight float64)

    const fieldClose = 0

    //go:wasmexport initialize
    func initialize(paramsPtr int32, paramsLen int32) int32 {
        return 0
    }

    //go:wasmexport on_bar
    func on_bar(t int32) int64 {
        n := get_symbol_count()
        for i := int32(0); i < n; i++ {
            if get_series_len2(i) < 2 {
                continue
            }
            prev := get_bar2(i, -1, fieldClose)
            last := get_bar2(i, 0, fieldClose)
            if prev == prev && last == last && prev > 0 && last > prev {
                emit_target2(i, 0.1)
            }
        }
        return 0
    }

    //go:wasmexport finalize
    func finalize() int64 {
        return 0
    }

    func main() {}

Output only the complete Go code, nothing else.`

const UserPromptTemplate = `Write a Go trading strategy for:

%s

Follow all the rules in the system prompt. Output ONLY the Go source file.`

const FixPromptTemplate = `The following Go code has compilation errors. Fix the errors and return the corrected code.

Original code:
%s

Compiler errors:
%s

Rules:
- Fix ONLY the compilation errors
- Do not change the strategy logic
- Keep the wasm ABI shape (package main, //go:wasmexport initialize/on_bar/finalize, no imports)
- Output ONLY the corrected Go source file
- No markdown fences`
