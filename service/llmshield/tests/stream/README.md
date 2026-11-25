# 普通流式高级模式端到端验证

在 Go SDK 根目录运行：

```bash
go run ./service/llmshield/tests/stream
```

配置、测试长文本和历史消息参照 Python SDK 的 `byteplussdkllmshield/tests/test.py`，直接使用 BP Test 的 Host、AK、SK、AppID 和 Region。

每片 12 个 Unicode 字符，间隔 3ms，固定送检窗口为 12；最后一片设置 `UseStream=2`。不使用旧 response cache window。

脚本打印每片请求、Replacement 增量、完整 MultiPart、降级信息和完整响应 JSON。最终检查累计 Replacement 增量与 EOS 完整快照一致，并至少产生两次非空增量。失败时返回非零退出码。

Go SDK 原有送检长度使用 UTF-8 字节数，因此中文分片的实际送检时机可能与 Python 不同。
