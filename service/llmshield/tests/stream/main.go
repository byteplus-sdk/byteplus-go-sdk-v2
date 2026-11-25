package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/service/llmshield"
)

// 自测环境 (BP Test)，与 Python tests/test.py 保持一致。
const (
	host               = "https://ap-southeast-1.sdk.access-bp-test.llm-shield.omni-shield.ai"
	ak                 = "AKAPMmYzMDU5ZDE1OWE3NDM2M2JiOTk1MjEzMWFkOTQ0NzI"
	sk                 = "WkdFd1ptWTRNMlF5TWpKak5HSmtNMkk0WkRWbU9XVTVOMlE0T1ROalkyRQ=="
	appID              = "app-dbu6vuugo8vjamn8bk10"
	region             = "ap-southeast-1"
	chunkSize          = 12 // Unicode 字符数；SDK 送检窗口仍使用其原有长度语义。
	sleepMillis        = 3
	enableAdvancedMode = true
	reviewChunkBytes   = chunkSize
	debug              = false
	timeout            = 60 * time.Second
)

const longText = "日本 This is a long piece of English 日本 text that we use for testing the stream moderation capability of the SDK. " +
	"The text is intentionally long enough to be split into multiple chunks so that the ModerateV2StreamSession " +
	"can process each segment sequentially with use_stream flags indicating intermediate versus final chunks. " +
	"We keep adding more filler content here to ensure the total length comfortably exceeds several times the " +
	"chunk size configured above. This paragraph continues with additional words to make sure the buffer is well " +
	"filled and the streaming logic has plenty of data to work through end to end without hitting any short-input edge case. " +
	"Here is yet another sentence to pad the input further so we get numerous round trips between client and server. " +
	"Filler filler filler content content content more words words words and more sentences to keep the chunks coming."

func newStreamSession() *llmshield.ModerateV2StreamSession {
	return &llmshield.ModerateV2StreamSession{
		EnableAdvancedMode: enableAdvancedMode,
		SendWindowBytes:    reviewChunkBytes,
		Debug:              debug,
	}
}

func message(role, content string) *llmshield.MessageV2 {
	return &llmshield.MessageV2{Role: role, Content: content, ContentType: llmshield.ContentTypeV2_TEXT}
}

func getReplacement(response *llmshield.ModerateV2Response) *llmshield.MessageV2 {
	if response == nil || response.Result.Decision == nil || response.Result.Decision.Detail == nil ||
		response.Result.Decision.Detail.ReplaceDetail == nil {
		return nil
	}
	return response.Result.Decision.Detail.ReplaceDetail.Replacement
}

func printClientResponse(chunkIdx int, response *llmshield.ModerateV2Response) error {
	if response == nil {
		fmt.Printf("[客户端返回] chunk=%d response=nil，未触发送检\n", chunkIdx)
		return nil
	}
	replacement := getReplacement(response)
	content := ""
	if replacement != nil {
		content = replacement.Content
	}
	decisionType := llmshield.DecisionTypeV2(0)
	if response.Result.Decision != nil {
		decisionType = response.Result.Decision.DecisionType
	}
	fmt.Printf("[客户端返回] chunk=%d 收到响应 hasIncrement=%t degraded=%t decisionType=%d\n",
		chunkIdx, content != "", response.Result.Degraded, decisionType)
	fmt.Printf("[客户端返回] chunk=%d replacement.content=%q\n", chunkIdx, content)
	if replacement != nil {
		for idx, part := range replacement.MultiPart {
			if part != nil {
				fmt.Printf("[客户端返回] chunk=%d replacement.multi_part[%d].content=%s\n", chunkIdx, idx, part.Content)
			}
		}
	}
	if content == "" {
		fmt.Printf("[客户端返回] chunk=%d 无 Replacement 增量；首次快照或相邻结果尚未确认新增前缀\n", chunkIdx)
	}
	if response.Result.Degraded {
		fmt.Printf("[客户端返回] chunk=%d 服务降级 request_id=%s reason=%s\n",
			chunkIdx, response.ResponseMetadata.RequestId, response.Result.DegradeReason)
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	fmt.Printf("[客户端返回] chunk=%d response=%s\n", chunkIdx, raw)
	return nil
}

func moderateStream(client *llmshield.Client) error {
	session := newStreamSession()
	fmt.Printf("ModerateV2StreamSession 已初始化: advancedMode=%t reviewChunkBytes=%d chunkSize=%d debug=%t\n",
		enableAdvancedMode, reviewChunkBytes, chunkSize, debug)
	history := []*llmshield.MessageV2{
		message("user", "请给我一份十一出行计划"),
		message("system", "你是一个智能助手"),
		message("assistant", "你是一个智能助手"),
	}
	runes := []rune(longText)
	var joined strings.Builder
	var finalResponse *llmshield.ModerateV2Response
	var responseCount, nilCount, incrementCount int
	for start, chunkIdx := 0, 1; start < len(runes); start, chunkIdx = start+chunkSize, chunkIdx+1 {
		end := start + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		useStream := int64(1)
		if end == len(runes) {
			useStream = 2
		}
		request := &llmshield.ModerateV2Request{
			Scene: appID, UseStream: useStream, Message: message("assistant", string(runes[start:end])), History: history,
		}
		fmt.Printf("[客户端发送] chunk=%d useStream=%d content=%q\n", chunkIdx, useStream, request.Message.Content)
		response, err := client.ModerateStream(request, session)
		if err != nil {
			return fmt.Errorf("chunk=%d ModerateStream failed: %w", chunkIdx, err)
		}
		if err := printClientResponse(chunkIdx, response); err != nil {
			return err
		}
		if response == nil {
			nilCount++
		} else {
			responseCount++
			if response.ResponseMetadata.HTTPCode != 200 {
				return fmt.Errorf("chunk=%d HTTP status=%d", chunkIdx, response.ResponseMetadata.HTTPCode)
			}
			if response.ResponseMetadata.Error != nil && (response.ResponseMetadata.Error.Code != "" || response.ResponseMetadata.Error.CodeN != 0) {
				return fmt.Errorf("chunk=%d server error: %+v", chunkIdx, response.ResponseMetadata.Error)
			}
			if replacement := getReplacement(response); replacement != nil {
				joined.WriteString(replacement.Content)
				if replacement.Content != "" {
					incrementCount++
				}
			}
		}
		if useStream == 2 {
			finalResponse = response
		}
		if sleepMillis > 0 {
			time.Sleep(sleepMillis * time.Millisecond)
		}
	}

	fmt.Println("\n最终审核结果（JSON格式）:")
	raw, err := json.MarshalIndent(finalResponse, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	fmt.Printf("[验证统计] responses=%d nilResponses=%d increments=%d\n", responseCount, nilCount, incrementCount)
	fmt.Printf("[验证] 累计 Replacement 增量: %s\n", joined.String())
	fmt.Printf("[验证] EOS 完整 Replacement 快照: %s\n", session.LastReplacementContent)
	if finalResponse == nil || getReplacement(finalResponse) == nil {
		return fmt.Errorf("EOS 没有 Replacement，无法验证该场景的增量拼接")
	}
	if joined.String() != session.LastReplacementContent {
		return fmt.Errorf("累计 Replacement 增量与 EOS 完整快照不一致")
	}
	if finalResponse.Result.Degraded {
		return fmt.Errorf("EOS 服务降级，不能作为正常 Replacement 验证通过")
	}
	if incrementCount < 2 {
		return fmt.Errorf("只有 %d 次非空增量，未覆盖多窗口增量输出", incrementCount)
	}
	fmt.Println("[验证通过] 多窗口 Replacement 增量拼接与 EOS 完整快照一致")
	return nil
}

func main() {
	llmshield.SetServiceDev(true)
	client := llmshield.NewAdvanced(host, ak, sk, region, timeout, "", 100)
	if client == nil {
		fmt.Fprintln(os.Stderr, "[验证失败] 创建客户端失败")
		os.Exit(1)
	}
	fmt.Printf("原始长文本: %s\n文本长度: %d 字符\n切分大小: %d 字符\n%s\n",
		longText, len([]rune(longText)), chunkSize, strings.Repeat("=", 60))
	if err := moderateStream(client); err != nil {
		fmt.Fprintln(os.Stderr, "[验证失败]", err)
		os.Exit(1)
	}
}
