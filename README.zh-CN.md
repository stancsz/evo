# Lite Skill - AI Agent Skill Runtime

[本地 CoRA 技能路由与训练数据导出](docs/cora.md)

[持续学习、学生模式与本地训练数据导出](docs/episodes.md)

[English](README.md) · [中文作者指南](docs/author.zh-CN.md) · [完整练习](docs/author.md) · [本地遥测](docs/telemetry.md)

让强模型把经验写成可验证的技能，让执行端只加载这次任务需要的知识。Lite Skill 把 Markdown、LLM Wiki、检查清单和 OpenTelemetry 集中在一个 Go 程序里。

## 成功案例 · 四个技能和全局 AGENTS.md

我们在 Codex 和 Claude Code 各测试了 5 个组件。入口只保留关键约束和查找指令，详细步骤由 Go 程序按任务读取。下表展示了同一批安装文件在迁移前后的 [10 组配对结果](docs/evidence/host-replay.json)。

| 宿主 | 指标 | 旧版 | 新版 | 节省 |
| --- | --- | ---: | ---: | ---: |
| Codex | 入口提示词，5 个组件 | 16,150 | 1,478 | 90.85% |
| Codex | 完整重放，入口 + 命令 + 回复 | 27,062 | 11,034 | 59.23% |
| Claude Code | 入口提示词，5 个组件 | 16,434 | 1,478 | 91.01% |
| Claude Code | 完整重放，入口 + 命令 + 回复 | 25,401 | 9,089 | 64.22% |

十组配对在改动后全部下降，改动后每个组件的入口提示词都低于 400 个 Token。

| 组件 | Codex 入口，旧版 → 新版 | Claude Code 入口，旧版 → 新版 |
| --- | ---: | ---: |
| Offload | 7,648 → 371 | 7,648 → 371 |
| Advisor | 4,469 → 296 | 4,469 → 296 |
| Second Brain | 2,156 → 213 | 2,440 → 213 |
| Global AGENTS.md | 1,004 → 394 | 1,004 → 394 |
| Next | 873 → 204 | 873 → 204 |
| **合计** | **16,150 → 1,478** | **16,434 → 1,478** |

用 `o200k_base` 统计入口文本，再把示例任务的命令和本地实际返回的内容计入回放。测试统一了路径写法，模拟了钩子和导入文本。节省比例只适用于这些场景的上下文长度，未测量付费模型用量。

在仓库根目录运行以下命令可核对两端的合计值。

```sh
jq -r '.rows | group_by(.host)[] | "\(.[0].host): entry \(map(.entry_before)|add) -> \(map(.entry_after)|add), replay \(map(.replay_before)|add) -> \(map(.replay_after)|add)"' docs/evidence/host-replay.json
```

命令只对已提交的计数求和。原始测试输入保留在本地。

## Token 节省实测

无关章节从 1 个增加到 **100 个**，新版入口仍只需 **104 个 Token**，完整调用仍只需 **506 个 Token**。

| Token 数 | 旧版 | 新版 | 节省 |
| --- | ---: | ---: | ---: |
| 入口 · 1 节 | 130 | 104 | 20% |
| 入口 · 100 节 | 1,813 | 104 | **94.3%** |
| 完整调用 · 1 节 | 698 | 506 | 27.5% |
| 完整调用 · 100 节 | 2,382 | 506 | **78.8%** |
| 无检索回复 | 26 | 26 | 无额外开销 |

这次 `clean-cells` 合成任务对比了[旧版 `385c939`](https://github.com/stancsz/lite-skill/commit/385c93944b73d92f87749df37e4b17bdddab8764) 和[新版 `712ba32`](https://github.com/stancsz/lite-skill/commit/712ba323cddea46bdd04651e48e08f93599130ef)，使用同一条已验证经验和同一个分词器 `o200k_base`。完整调用统计入口、查询、经验召回和展开过程中的命令与回复，不含宿主提示词和模型推理。动态生成的经验 ID 会让旧版计数略有波动。[复现实测](docs/retrieval.md#measure-the-exchange)。

## 按需检索指令和经验

知道操作 ID 时直接运行 `lite-skill run skills/lite-skill --evidence learn`。不知道 ID 时用 `lite-skill ask skills/lite-skill learn` 查找。需要更多内容时用 `lite-skill show skills/lite-skill learn` 展开单条结果。简单任务直接运行 `lite-skill run PATH`，跳过检索。

要同时召回已验证的历史经验，在查询时加上来自可信任务上下文的 `--skill ID --version V --trigger CODE`。个人笔记和联网搜索保持独立。参见[检索与基准说明](docs/retrieval.md)。

## 快速开始

使用 Go 1.25 或更新版本，在仓库根目录运行以下命令。请确认 Go 的 bin 目录在 PATH 中。

```sh
go install ./cmd/lite-skill
lite-skill run examples/hello-lite --evidence workflow
lite-skill profile examples/learning
lite-skill optimize examples/learning --out shorter
lite-skill benchmark --baseline examples/learning --candidate shorter
lite-skill telemetry report
```

- **Context Profiler** 找出入口、按需文档和重复引用的开销。
- **Skill Compiler** 将作者明确标记为可选的内容提取到新目录，保留原始文件。
- **Skill Benchmark** 对照入口字节、文件集合及内容变化。布局变化后要重新验证行为。

## 把经验变成下一版

[表格清理示例](examples/learning/SKILL.md)演示如何处理混合空格和制表符。作者提交规则与验收用例，运行时验证并记录经验。两次不同运行成功复用后，可生成带出处的未激活版本。新版本可以脱离原记忆库，使用额外的中文样本验证，并直接处理标准输入。

运行 `go test -count=1 ./cmd/lite-skill -run TestAuthorJourney` 可以复现完整过程。本地经验和遥测默认开启，网络导出需显式调用。程序不会自动覆盖原有技能或替换宿主策略。

主模型实际节省的额度、弱模型成功率以及长期质量尚未通过真实模型对照实验验证。
