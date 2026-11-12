package byteplusquery

// Copy from https://github.com/aws/aws-sdk-go
// May have been modified by Byteplus.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"reflect"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/byteplusutil"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/request"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/response"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/special"
)

// UnmarshalHandler is a named request handler for unmarshaling byteplusquery protocol requests
var UnmarshalHandler = request.NamedHandler{Name: "byteplussdk.byteplusquery.Unmarshal", Fn: Unmarshal}

// UnmarshalMetaHandler is a named request handler for unmarshaling byteplusquery protocol request metadata
var UnmarshalMetaHandler = request.NamedHandler{Name: "byteplussdk.byteplusquery.UnmarshalMeta", Fn: UnmarshalMeta}

// Unmarshal unmarshals a response for an BYTEPLUS Query service.
func Unmarshal(r *request.Request) {
	defer r.HTTPResponse.Body.Close()
	if r.DataFilled() {
		body, err := ioutil.ReadAll(r.HTTPResponse.Body)
		r.SetResponseBody(body, err)
		if err != nil {
			fmt.Printf("read byteplusbody err, %v\n", err)
			r.Error = newResponseError(unmarshalErrorInfo{
				Request: r,
				Body:    body,
			}, request.ErrCodeRead, "failed to read response", err)
			return
		}

		var forceJsonNumberDecoder bool

		if r.Config.ForceJsonNumberDecode != nil {
			forceJsonNumberDecoder = r.Config.ForceJsonNumberDecode(r.Context(), r.MergeRequestInfo())
		}

		if reflect.TypeOf(r.Data) == reflect.TypeOf(&map[string]interface{}{}) {
			originalData := r.Data
			//如果使用map返回 发现精度丢失了 请设置强制JsonNumber 注意返回的整型会动float64->int64
			if err = json.Unmarshal(body, &r.Data); err != nil || forceJsonNumberDecoder {
				//try next
				decoder := json.NewDecoder(bytes.NewReader(body))
				decoder.UseNumber()
				if err = decoder.Decode(&r.Data); err != nil {
					fmt.Printf("Unmarshal err, %v\n", err)
					r.Error = newResponseError(unmarshalErrorInfo{
						Request: r,
						Body:    body,
					}, request.ErrCodeSerialization, "failed to decode response", err)
					return
				}
			}
			var info interface{}

			ptr, ok := r.Data.(*map[string]interface{})
			if !ok || ptr == nil {
				// Keep the output target available for retries and interceptors.
				r.Data = originalData
				r.Error = newResponseError(unmarshalErrorInfo{
					Request: r,
					Body:    body,
				}, "UnknownError", "non-standard response body: null response", nil)
				return
			}
			info, err = byteplusutil.ObtainSdkValue("ResponseMetadata.Error.Code", *ptr)
			if err != nil {
				r.Error = newResponseError(unmarshalErrorInfo{
					Request: r,
					Body:    body,
				}, request.ErrCodeSerialization, "failed to access response error code", err)
				return
			}
			if info != nil {
				if processBodyError(r, &response.ByteplusResponse{}, body, forceJsonNumberDecoder) {
					return
				}
			}

		} else {
			byteplusResponse := response.ByteplusResponse{}
			if processBodyError(r, &byteplusResponse, body, forceJsonNumberDecoder) {
				return
			}

			if _, ok := reflect.TypeOf(r.Data).Elem().FieldByName("Metadata"); ok {
				if byteplusResponse.ResponseMetadata != nil {
					byteplusResponse.ResponseMetadata.HTTPCode = r.HTTPResponse.StatusCode
				}
				r.Metadata = *(byteplusResponse.ResponseMetadata)
				reflect.ValueOf(r.Data).Elem().FieldByName("Metadata").Set(reflect.ValueOf(byteplusResponse.ResponseMetadata))
			}

			var (
				b      []byte
				source interface{}
			)

			if r.Config.CustomerUnmarshalData != nil {
				source = r.Config.CustomerUnmarshalData(r.Context(), r.MergeRequestInfo(), byteplusResponse)
			} else {
				if sp, ok := special.ResponseSpecialMapping()[r.ClientInfo.ServiceName]; ok {
					source = sp(byteplusResponse, r.Data)
				} else {
					source = byteplusResponse.Result
				}
			}

			if b, err = json.Marshal(source); err != nil {
				fmt.Printf("Unmarshal err, %v\n", err)
				r.Error = newResponseError(unmarshalErrorInfo{
					Request:  r,
					Response: &byteplusResponse,
					Body:     body,
				}, request.ErrCodeSerialization, "failed to encode response result", err)
				return
			}
			if err = json.Unmarshal(b, &r.Data); err != nil || forceJsonNumberDecoder {
				decoder := json.NewDecoder(bytes.NewReader(b))
				decoder.UseNumber()
				if err = decoder.Decode(&r.Data); err != nil {
					fmt.Printf("Unmarshal err, %v\n", err)
					r.Error = newResponseError(unmarshalErrorInfo{
						Request:  r,
						Response: &byteplusResponse,
						Body:     body,
					}, request.ErrCodeSerialization, "failed to decode response result", err)
					return
				}
			}
		}

	}
}

// UnmarshalMeta unmarshals header response values for an BYTEPLUS Query service.
func UnmarshalMeta(r *request.Request) {

}

func processBodyError(r *request.Request, byteplusResponse *response.ByteplusResponse, body []byte, forceJsonNumberDecoder bool) bool {
	//防止精度问题 第一次转换 无视 保持原body内容不会失去精度
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&byteplusResponse); err != nil {
		fmt.Printf("Unmarshal err, %v\n", err)
		r.Error = newResponseError(unmarshalErrorInfo{
			Request:  r,
			Response: byteplusResponse,
			Body:     body,
		}, request.ErrCodeSerialization, "failed to decode response", err)
		return true
	}

	// Stop malformed TOP responses before Unmarshal writes response metadata.
	if byteplusResponse == nil || byteplusResponse.ResponseMetadata == nil {
		r.Error = newResponseError(unmarshalErrorInfo{
			Request:  r,
			Response: byteplusResponse,
			Body:     body,
		}, "UnknownError", "non-standard response body without ResponseMetadata", nil)
		return true
	}
	if byteplusResponse.ResponseMetadata.Error != nil && byteplusResponse.ResponseMetadata.Error.Code != "" {
		processUnmarshalError(unmarshalErrorInfo{
			Request:  r,
			Response: byteplusResponse,
			Body:     body,
		})
		return true
	}
	return false
}
