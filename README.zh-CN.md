# Evo

[English](README.md) | **简体中文** · [快速开始](#快速开始) · [技能入口](skills/evo/SKILL.md)

**只想处理一段背景音，为什么要把调色教程也读一遍？**

用 Evo 管理技能，智能体可以按需查阅说明。在[视频编辑示例](examples/video/SKILL.md)里搜索 `room tone`，就能找到音频指南，省下加载无关章节的上下文。

验证有效的做法可以整理成补丁。你审核通过后，它才会写进长期使用的技能说明。

## 一起改进

[反馈漏掉的内容](https://github.com/stancsz/evo/issues/new?labels=retrieval)，附上精简的 Markdown、搜索词和预期段落。也欢迎[试用审核流程](https://github.com/stancsz/evo/issues/new?labels=learning)，说说哪条建议值得保留，哪条应该拒绝。

## 架构

智能体选择要加载的内容。Rust 负责检索，Python 负责验证结果并提出修改建议。只有经过人工审核并应用的改动才会成为稳定指南。

```mermaid
flowchart LR
    agent["智能体"] --> cli["Evo 命令行 · Rust"]
    cli --> ask["ask"]
    cli --> verify["verify · Python"]
    cli --> learn["learn · Python"]
    stable["SKILL.md 和关联文档"] --> ask
    verify --> state["本地证据与建议"]
    state -.->|已验证的建议| ask
    state --> learn
    learn -->|修改提案| review["人工审核"]
```

[查看检索与学习流程（英文）](docs/architecture.md)

## 快速开始

使用稳定版 Rust，在仓库根目录运行以下命令。只有验证和学习需要 Python 3.10 或更高版本。

```sh
cargo install --path . --locked
evo ask examples/video
evo ask examples/video editing color-grading
evo ask examples/video audio
evo learn examples/cells --audit
```

单个 SKILL.md 即可使用。通过 Markdown 链接组合多个子技能，在 Required 标题下显式链接必要规则。大型技能可按 Google OKF 组织。入口、导航、流程、细节是四个概念层级，实际深度不限。

- `evo ask` 只读取文档。智能体决定如何组合需要的内容。
- `evo verify` 从标准输入读取 JSON。先审查脚本，再传入 --trust。脚本以当前用户权限运行。
- `evo learn` 审查技能，记录反馈，生成可供审查的补丁。默认需要两个不同输入通过检查，经验才会作为临时建议出现。

连续三次实际使用反馈无帮助时，Evo 会标记该版本为灰色，建议修复索引、合并或回收。技能仍可使用，不会自动删除。
