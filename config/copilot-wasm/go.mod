// copilot-wasm 是 Copilot 本地编译门的空模块（CORE-AI-GEN-WASM-CARRIER C2）。
//
// 生成源码是 host-ABI 形状：package main + 五个 //go:wasmimport 声明，
// 零 import。这里只需要一个可编译的模块边界，不放任何依赖 —— 用它而不是
// core 模块，是为了让预检只验「形状能否编译」，不去解析 core 的依赖图。
module copilotwasm

go 1.26.11
