# 如何开发轻量 Skill

让强模型写出操作边界和验收用例，让执行端只读取当前步骤需要的证据。以下操作在仓库根目录运行。

1. **创建**。用 `lite-skill init my-skill` 创建入口和清单。在 SKILL.md 保留触发条件、最小命令和不可延迟的限制。把长说明写进 knowledge，按需链接。
2. **定义检查**。参考 [hello-lite](../examples/hello-lite/lite-skill.yaml) 声明需要的文件、检查阶段和证据行号。确认修改后用 `lite-skill lock my-skill --reviewed` 更新摘要。先调查未知差异，再决定是否接受。
3. **安装**。用 `lite-skill install my-skill --out installed-copy` 创建副本。运行 `lite-skill run installed-copy` 检查前置和完成条件。只有指定 `--evidence ID` 才回传对应片段。
4. **优化**。用 `profile` 区分入口与延迟加载的字节。`compile` 会保留可执行技能清单、检查项和声明的文件。纯 Markdown 技能沿用链接索引。用 `ask PATH QUERY` 搜索操作段落，按需用 `show PATH ID` 展开。`optimize` 只抽取作者明确标为 `## Optional: 主题` 的段落，并检查 `## Always-on rules`。`benchmark` 比较文件内容和大小。调整布局后要单独验证行为。
5. **积累经验**。用独立的 `LITE_SKILL_HOME` 运行[完整示例](author.md)。先验证候选笔记，再进行两次独立复用。只有相同技能、版本、触发条件、用例摘要和经验内容的记录才能支持生成新版。
6. **固化**。`materialize` 输出未激活的规则候选。用新的 [保留用例](../examples/learning/held-out.json) 在空记忆下执行。通过后可以用 `--stdin` 处理自己的输入。保留原版本，复核必要权限，避免自动覆盖。
7. **观察**。`telemetry report` 查看本地开销与召回结果。估算字节和实际模型费用分开看。默认不联网导出，也不访问个人 Second Brain。

当前允许四种纯文本变换，详见[规则与用例格式](author.md)。复杂业务逻辑需由开发者编写受信任的校验器。普通作者无需写 Go 就能使用清单、检索和已有规则。
