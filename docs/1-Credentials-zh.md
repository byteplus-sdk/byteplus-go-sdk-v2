[← 概览](0-Overview-zh.md) | 访问凭据[(English)](1-Credentials.md) | [Endpoint 配置 →](2-Endpoint-zh.md)

---

## 访问凭据

Byteplus Go SDK 支持多种认证方式，开发者可根据业务需求选择合适的方式接入。

绑定到 session 的内置 STS/OIDC/SAML Provider 按以下顺序选择代理：显式
`ProxyURL` > 与 STS 请求协议对应的客户端 `HTTPProxy`/`HTTPSProxy` > 原传输层行为。
下方示例未配置客户端代理。零配置 OIDC/SAML 使用标准默认 Transport，并遵循环境
代理变量；AssumeRole 保留上游 Transport，其代理与 TLS 行为可能不同。Session 和
服务客户端构造时绑定独立 Provider 快照与缓存，之后修改源 Provider 不影响已有绑定。
独立调用 STS 的一次性接口没有客户端代理兜底层，详见[代理配置](4-Proxy-zh.md)。

### 凭证提供者概览

| 提供者 | 用途 | 自动刷新 | 典型场景 |
| --- | --- | --- | --- |
| `StaticCredentials` | 静态 AK/SK(/Token) | 否 | 长期服务端凭证 |
| `EnvCredentials` | 从环境变量读取 | 否 | CI/CD 和容器环境注入 |
| `StsCredentials` | STS AssumeRole | 是 | 基于角色的临时凭证 |
| `OIDCCredentialsProvider` | STS AssumeRoleWithOIDC | 是 | OIDC 联合身份认证 |
| `SAMLCredentialsProvider` | STS AssumeRoleWithSAML | 是 | SAML 联合身份认证 |
| `CliProvider` | 从 `~/.byteplus/config.json` 读取 | 取决于 mode | 复用 CLI 登录/配置 |
| `EcsRoleProvider` | 从 ECS IMDS (IMDSv2) 读取 | 是 | ECS 实例角色凭证 |
| `DefaultCredentialProvider` | 4 步凭证链 | 取决于委托的提供者 | 应用代码中无需 AK/SK |

环境变量设置可以参考 [环境变量](EnvironmentVariables-zh.md)。

### AK、SK设置

AK/SK 是由Byteplus用户在控制台创建的一对永久访问密钥。SDK 使用该密钥对每次请求进行签名，从而完成身份验证。

> ⚠️ **注意事项**
>
> 1. 不得在客户端嵌入或暴露 AK/SK。
> 2. 推荐使用配置中心或环境变量存储密钥。
> 3. 配置合理的最小权限访问策略。

```go
func main() {
	ak, sk, region := "Your AK", "Your SK", "ap-southeast-1"
	config := byteplus.NewConfig().
		WithRegion(region).
		// 1. credentials.NewStaticCredentials 是输入静态ak和sk可能泄漏会导致AK/SK泄漏，生产环境不能这样使用
		WithCredentials(credentials.NewStaticCredentials(ak, sk, ""))
		// 2. credentials.NewEnvCredentials() 不用传入任何参数，会从环境变量中读取：BYTEPLUS_ACCESS_KEY、BYTEPLUS_SECRET_KEY、BYTEPLUS_SESSION_TOKEN，生产环境建议使用这个
		// WithCredentials(credentials.NewEnvCredentials())

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### STS Token设置

STS（Security Token Service）是Byteplus提供的临时访问凭证机制。开发者通过服务端调用 STS 接口获取临时凭证（临时 AK、SK 和 Token），有效期可配置，适用于安全要求较高的场景。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，建议不要超过1小时。

```go
func main() {
	ak, sk, token, region := "Your AK", "Your SK", "Your token", "ap-southeast-1"
	config := byteplus.NewConfig().
		WithRegion(region).
		// 1. credentials.NewStaticCredentials 是输入静态ak和sk可能泄漏会导致AK/SK泄漏，生产环境不推荐这样使用
		WithCredentials(credentials.NewStaticCredentials(ak, sk, token))
		// 2. credentials.NewEnvCredentials() 不用传入任何参数，会从环境变量中读取：BYTEPLUS_ACCESS_KEY、BYTEPLUS_SECRET_KEY、BYTEPLUS_SESSION_TOKEN，生产环境建议使用这个
		// WithCredentials(credentials.NewEnvCredentials())
	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### AssumeRole

动态访问凭证信息，支持动态刷新，在 STS 临时 Token 过期前 60 秒会进行自动刷新，避免临界时间点 Token 过期。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，最长不能超过12小时。
> 3. 细粒度角色: 角色应绑定精细的访问控制策略，仅允许访问特定服务、资源、操作，防止角色滥用。

#### 方式一：使用 WithOptions（推荐）

```go
package main

import (
	"os"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewStsCredentialsWithOptions(
			os.Getenv("BYTEPLUS_ACCESS_KEY"), // 子账号AK（必填）
			os.Getenv("BYTEPLUS_SECRET_KEY"), // 子账号SK（必填）
			"RoleName",                         // 扮演角色名称（必填）
			"123456",                           // 被扮演的主账号ID（必填）
			// 以下为可选配置，不传则使用默认值
			// func(o *credentials.StsAssumeRoleOptions) {
			//     o.Host = "open.byteplusapi.com" // STS 域名
			//     o.Region = "ap-southeast-1"           // STS region
			//     o.Schema = "https"                // STS schema
			//     o.Timeout = 5 * time.Second       // 请求超时时间
			//     o.DurationSeconds = 900           // 临时凭证有效期（秒），默认 3600
			//     o.Policy = `{"Statement":[...]}`  // session policy JSON
			//     o.MaxRetries = 3                  // 重试次数；<= 0 使用默认 3
			//     o.RetryInterval = 1 * time.Second // 重试间隔；<= 0 回退到 1s
			//     o.ProxyURL = "http://user:pass@10.0.0.1:8080" // 访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			//     o.CAFile = "/path/to/ca.pem"      // 自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			//     o.InsecureSkipVerify = false      // 传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调（自签证书 / 代理拦截），生产禁用
			// },
		))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用 StsValue 结构体

```go
func main() {
	ak, sk, region := "Your AK", "Your SK", "ap-southeast-1"
	config := byteplus.NewConfig().
		WithRegion(region).
		WithCredentials(credentials.NewStsCredentials(credentials.StsValue{
			AccessKey:       ak,              // 子账号AK,最好从环境变量获取：os.Getenv("BYTEPLUS_ACCESS_KEY")
			SecurityKey:     sk,              // 子账号SK，最好从环境变量获取：os.Getenv("BYTEPLUS_SECRET_KEY")
			RoleName:        "RoleName",      // 扮演角色名称
			Host:            "Host",          // 请求的sts域名
			Region:          "Region",        // 请求sts的region信息
			AccountId:       "123456",        // 被扮演的主账号ID，即角色所属的主账号ID
			Schema:          "Schema",        // 请求sts的schema信息
			Timeout:         5 * time.Second, // 请求sts的超时时间
			DurationSeconds: 900,             // STS临时凭证过期时长，单位为秒
			// Policy: 可选的 session policy JSON，用于进一步收窄临时凭证的权限，例如：`{"Statement":[{"Effect":"Allow","Action":["vpc:DescribeVpcs"],"Resource":["*"]}]}`,
			MaxRetries:    3,                 // 可选：AssumeRole 失败时的额外重试次数；<= 0 使用默认 3
			RetryInterval: 1 * time.Second,   // 可选：重试间隔；<= 0 时回退到 1s
			// ProxyURL:           "http://user:pass@10.0.0.1:8080", // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// CAFile:             "/path/to/ca.pem",                // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// InsecureSkipVerify: false,                            // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调（自签证书 / 代理拦截），生产禁用
		}))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### AssumeRoleOIDC

STS AssumeRoleOIDC（Security Token Service）是Byteplus提供的临时访问凭证机制。开发者通过oidc_token在服务端调用 STS 接口获取临时凭证（临时 AK、SK 和 Token），有效期可配置，适用于安全要求较高的场景。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，建议不要超过1小时。
> 3. Go SDK 中 OIDC Token 需要存储在文件中。

#### 方式一：使用 WithOptions（推荐）

```go
func main() {
	p := credentials.NewOIDCCredentialsProviderWithOptions(
		"/path/to/oidc_token_file", // OIDC Token 文件路径（必填）
		"Your Role Trn",            // 角色 TRN（必填）
		func(o *credentials.OIDCProviderOptions) {
			// o.RoleSessionName = ""                         // env: BYTEPLUS_OIDC_ROLE_SESSION_NAME（可选）
			// o.Policy = ""                                  // env: BYTEPLUS_OIDC_ROLE_POLICY（可选）
			// o.Endpoint = ""                                // env: BYTEPLUS_OIDC_STS_ENDPOINT（可选）
			// o.DurationSeconds = 3600                       // 有效期，默认 3600
			// o.MaxRetries = byteplus.Int(3)                  // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second              // 可选：重试间隔；<= 0 时回退到 1s
			// o.ProxyURL = "http://user:pass@10.0.0.1:8080"  // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// o.CAFile = "/path/to/ca.pem"                   // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// o.InsecureSkipVerify = false                   // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
		},
	)

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}

	svc := vpc.New(sess)
	resp, err := svc.DescribeVpcs(&vpc.DescribeVpcsInput{})
	if err != nil {
		panic(err)
	}
	fmt.Println(resp)
}
```

> 提示：`credentials.NewOIDCCredentialsProviderFromEnv()` 可从环境变量直接构造，无需传入任何参数。

#### 方式二：使用结构体字面量

```go
func main() {
	p := &credentials.OIDCCredentialsProvider{
		OIDCTokenFilePath: "/path/to/oidc_token_file", // env: BYTEPLUS_OIDC_TOKEN_FILE（必填）
		RoleTrn:           "Your Role Trn",            // env: BYTEPLUS_OIDC_ROLE_TRN（必填）
		RoleSessionName:   "",                         // env: BYTEPLUS_OIDC_ROLE_SESSION_NAME（可选）
		Policy:            "",                         // env: BYTEPLUS_OIDC_ROLE_POLICY（可选）
		Endpoint:          "",                         // env: BYTEPLUS_OIDC_STS_ENDPOINT（可选）
		DurationSeconds:   3600,                       // 有效期
		MaxRetries:        byteplus.Int(3),            // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
		RetryInterval:     1 * time.Second,            // 可选：重试间隔；<= 0 时回退到 1s
		// ProxyURL:           "http://user:pass@10.0.0.1:8080", // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
		// CAFile:             "/path/to/ca.pem",                // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
		// InsecureSkipVerify: false,                            // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
	}

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}

	svc := vpc.New(sess)
	resp, err := svc.DescribeVpcs(&vpc.DescribeVpcsInput{})
	if err != nil {
		panic(err)
	}
	fmt.Println(resp)
}
```

### AssumeRoleWithSAML

`SAMLCredentialsProvider` 通过 SAML 2.0 IdP 返回的 SAML 断言调用 STS `AssumeRoleWithSAML` 接口换取临时凭证，并在到期前自动刷新。

> ⚠️ **注意事项**
>
> 1. **最小权限原则**：仅授予必要的权限。
> 2. **合理的有效期**：建议不超过 1 小时。
> 3. `SAMLAssertion` 为 IdP 返回的 base64 编码的 SAML Response。

#### 方式一：使用 WithOptions（推荐）

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	p := credentials.NewSAMLCredentialsProviderWithOptions(
		"trn:iam::1234567890:role/saml-role",      // 角色 TRN（必填）
		"trn:iam::1234567890:saml-provider/MyIdp", // SAML 提供者 TRN（必填）
		"BASE64_ENCODED_SAML_RESPONSE_FROM_IDP",   // SAML 断言（必填）
		func(o *credentials.SAMLProviderOptions) {
			// o.DurationSeconds = 3600                 // 有效期，默认 3600
			// o.MaxRetries = byteplus.Int(3)            // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second        // 可选：重试间隔；<= 0 时回退到 1s
			// o.ProxyURL = "http://user:pass@10.0.0.1:8080" // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// o.CAFile = "/path/to/ca.pem"                  // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// o.InsecureSkipVerify = false                  // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
		},
	)

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用便捷构造函数

```go
package main

import (
	"time"

	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	p := credentials.NewSAMLCredentialsProvider(
		"trn:iam::1234567890:role/saml-role",      // RoleTrn
		"trn:iam::1234567890:saml-provider/MyIdp", // SAMLProviderTrn
		"BASE64_ENCODED_SAML_RESPONSE_FROM_IDP",   // SAMLAssertion
	)
	p.DurationSeconds = 3600
	p.MaxRetries = byteplus.Int(3)    // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
	p.RetryInterval = 1 * time.Second // 可选：重试间隔；<= 0 时回退到 1s
	// p.ProxyURL = "http://user:pass@10.0.0.1:8080" // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
	// p.CAFile = "/path/to/ca.pem"                  // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
	// p.InsecureSkipVerify = false                  // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### 环境变量凭证提供者

`EnvProvider` 从环境变量中读取凭证。优先级顺序：

- Access Key: `BYTEPLUS_ACCESS_KEY` > `BYTEPLUS_ACCESS_KEY_ID`
- Secret Key: `BYTEPLUS_SECRET_KEY` > `BYTEPLUS_SECRET_ACCESS_KEY`
- Session Token: `BYTEPLUS_SESSION_TOKEN` (可选)

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewEnvCredentials())

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### CLI 配置文件凭证提供者

`CliProvider` 从 byteplus-cli 配置文件 (`~/.byteplus/config.json`) 读取凭证。

- 配置文件路径优先级：构造参数 > `BYTEPLUS_CLI_CONFIG_FILE` 环境变量 > `~/.byteplus/config.json`
- Profile 优先级：构造参数 > `BYTEPLUS_PROFILE` > `BYTEPLUS_CLI_PROFILE` > 配置中的 `current` > `default`

支持的 Profile 模式（不区分大小写）：

| 模式 | 说明 |
| --- | --- |
| `ak` / 空 | 从 profile 中读取静态 AK/SK |
| `sso` | 从 CLI sso 缓存读取 STS 凭证（SDK 默认在内存中刷新 access token；`RefreshCliCredentials` 可刷新并写回缓存） |
| `console-login` | 从 CLI console-login 缓存读取 STS 凭证（SDK 默认通过 OAuth `refresh_token` 在内存中刷新；`RefreshCliCredentials` 可刷新并写回缓存） |
| `ramrolearn` | STS AssumeRole（委托给 `StsProvider`） |
| `oidc` | STS AssumeRoleWithOIDC（委托给 `OIDCCredentialsProvider`） |
| `ecsrole` | ECS IMDS（委托给 `EcsRoleProvider`） |

使用 `console-login` 前，请先执行 `bp login`。CLI profile 中必须包含
`mode: "console-login"` 和 `login-session`。`CliProvider` 会从
`<cli-config-dir>/login/cache/<sha1(login_session)>.json` 读取 token cache
（默认 `~/.byteplus/login/cache/`，也可通过 `BYTEPLUS_LOGIN_CACHE_DIRECTORY`
覆盖），从 `access_token` 中解析 STS 凭证，并在 token 过期后通过 OAuth
`refresh_token` grant 刷新。默认只在内存中刷新、不写 CLI cache 文件；
需要写回时见下文运行时刷新行为。

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials/clicreds"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	// 使用默认配置路径和 profile
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(clicreds.NewCliCredentials("", ""))

	// 或者指定 profile
	// WithCredentials(clicreds.NewCliCredentials("", "prod"))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 运行时刷新行为（sso / console-login）

`sso` 与 `console-login` 模式下，SDK 提供两种刷新方式：

- **默认（`NewCliProvider` / `NewCliCredentials` / 默认凭证链）：只在内存中刷新**。
  每次需要续期时，SDK 都会重新读取 `~/.byteplus/login/cache/*.json`
  （console-login）或 `~/.byteplus/sso/cache/*.json`（SSO）；缓存中的
  `access_token` 尚未进入到期窗口（60 秒）时直接使用，否则用缓存中的
  `refresh_token` 调 OAuth `/token` 续期，结果只保存在内存中，不写任何文件。
  SSO 续期后再调用 CloudIdentity Portal `GetRoleCredentials` 获取 STS 三元组；
  console-login 从刷新后的 signin access token 中解析 STS。
- **主动刷新（`clicreds.RefreshCliCredentials`）：刷新并写回缓存**。适用于 bp
  及其他接入 CLI 凭证的命令行工具：在每次命令开始时调用，`access_token` 过期
  时续期并写回缓存，后续进程（包括默认方式）直接复用，不必每次都刷新。返回值
  `RefreshResult` 包含凭证以及 `Refreshed`、`Persisted`、`PersistErr`。

主动刷新遵循 bp 与各 SDK 共用的共享缓存协议（实现见
[`token_cache_store.go`](https://github.com/byteplus-sdk/byteplus-go-sdk-v2/blob/master/byteplus/credentials/clicreds/token_cache_store.go)、
[`refresh.go`](https://github.com/byteplus-sdk/byteplus-go-sdk-v2/blob/master/byteplus/credentials/clicreds/refresh.go)）：

- 刷新 OAuth token 不加锁；写回时持有 `<缓存文件>.lock`（以 O_EXCL 原子创建）。
  锁已存在时跳过写回；锁文件超过 10 秒（按修改时间）视为残留，删除后再试一次。
  持锁后重读缓存。
- 缓存已被删除（`bp logout` / `bp sso logout`）则不重建；缓存已被其他进程更新
  则放弃写回。这两种情况下 `Persisted` 为 `false`，`PersistErr` 为 `nil`。
- 写回以磁盘上的最新内容为基底，只覆盖本次更新的字段，保留其他字段，并通过
  临时文件 + rename 原子替换。
- 目录不可写、磁盘已满等写回失败时，`PersistErr` 给出原因；返回的凭证仍然
  可用，缓存文件保持原样，下一个进程会重新刷新。其他进程正在写回时静默跳过。
- 写回是“临时文件 + rename”的整文件原子替换，多个进程并发写入时文件始终
  完整，最后一次替换生效。
- `bp login` / `bp logout` 优先级最高：先删除锁文件，再写入或删除缓存。写回在
  rename 前会再次确认锁文件仍属于自己、缓存内容与持锁重读时逐字节一致；否则说明期间
  发生了 login / logout，跳过写回（`Persisted` 为 `false`，`PersistErr` 为 `nil`，
  凭证照常返回）。这只能缩小、不能完全消除与 login/logout 并发时的窗口：极端时序下，
  logout 后缓存可能被写回一次，或一次新的 login 被覆盖；重新执行 `bp logout` /
  `bp login` 即可。
- 需要长期复用同一凭证对象（如长时间运行的进程）时，可使用
  `clicreds.NewPersistentCliProvider`，后续到期续期同样会写回缓存
  （`LastPersistError` 返回最近一次写回失败的原因）。
- SDK 不写 `config.json`；SSO 的角色 STS 只保存在内存中。

两种方式的共同行为：

- **登出**：缓存被删除后，SDK 不会再用内存中的 `refresh_token` 续期；已经取得
  的 STS 在到期前仍可使用。
- **refresh_token 失效**：服务端拒绝 `refresh_token` 时，SDK 报错并提示重跑
  `bp login`（console-login）或 `bp sso login`（SSO）。由于每次续期都会重读
  缓存，之后 `bp login` / `bp sso login` 写入的新 token 会在下一次续期时生效。
- **并发**：进程内加锁串行化刷新。

```go
result, err := clicreds.RefreshCliCredentials("", "") // 默认配置文件；profile 依次取 BYTEPLUS_PROFILE > BYTEPLUS_CLI_PROFILE > 配置中的 current > "default"
if err != nil {
	panic(err)
}
if result.PersistErr != nil {
	// 凭证可用，只是未能写回缓存
}
fmt.Println(result.Value.AccessKeyID)
```

### ECS 实例角色凭证提供者

`EcsRoleProvider` 通过 ECS 实例元数据服务 (IMDSv2) 获取临时凭证。

- 角色名优先级：构造参数 > `BYTEPLUS_ECS_METADATA` 环境变量 > 从 IMDS 自动检测
- 禁用开关：`BYTEPLUS_ECS_METADATA_DISABLED=true`
- IMDS 端点：`http://100.96.0.96`（IMDSv2 基于 token 的认证）
- 凭证在过期前自动刷新（5 分钟缓冲窗口）

> ⚠️ **注意事项**
>
> 1. 仅在绑定了 IAM 角色的 ECS 实例上可用。
> 2. 自动检测会查询 IMDS 角色列表并使用找到的第一个角色。

#### 方式一：使用 WithOptions（推荐，支持自定义重试等配置）

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	p := credentials.NewEcsRoleProviderWithOptions(
		"your-ecs-role-name", // 角色名（为空时从 IMDS 自动检测）
		func(o *credentials.EcsRoleProviderOptions) {
			// o.MaxRetries = byteplus.Int(3)                 // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second             // 可选：重试间隔；<= 0 时回退到 1s
		},
	)

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用便捷构造函数

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	// 显式指定角色名
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(credentials.NewEcsRoleCredentials("your-ecs-role-name"))

	// 或者从 IMDS 自动检测角色名
	// WithCredentials(credentials.NewEcsRoleCredentials(""))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### 默认凭证提供者（凭证链）

当未显式配置凭证时，SDK 会自动使用 `DefaultCredentialProvider` —— 一个 4 步凭证链，按顺序尝试每个提供者，直到成功：

1. **EnvProvider** — 环境变量（`BYTEPLUS_ACCESS_KEY` / `BYTEPLUS_ACCESS_KEY_ID`）
2. **OIDCCredentialsProvider** — 从环境变量读取 OIDC（`BYTEPLUS_OIDC_TOKEN_FILE`、`BYTEPLUS_OIDC_ROLE_TRN`）
3. **CliProvider** — CLI 配置文件（`~/.byteplus/config.json`）
4. **EcsRoleProvider** — ECS IMDS（实例元数据）

默认启用 `reuseLastProviderEnabled=true`：首次成功解析后，后续调用复用缓存的提供者以提升性能，仅在缓存提供者失败时才回退到完整链遍历。

**隐式使用**（不配置凭证 —— SDK 自动使用默认凭证链）：

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	// 不设置 WithCredentials —— SDK 自动使用 DefaultCredentialProvider
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1")

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

**显式使用**（自定义默认凭证链，例如指定 ECS 角色名）：

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/credentials"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/defaults"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(defaults.NewDefaultCredentialProvider(
			func(o *credentials.DefaultCredentialProviderOptions) {
				o.RoleName = "my-ecs-role"
			},
		))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### CLI profile 或默认凭证链

`defaults.NewCliOrDefaultCredentials` 按与 `bp` 完全一致的规则选择凭证，便于接入
CLI 凭证的工具与 `bp` 行为保持一致：选中 CLI profile 时使用该 profile，否则使用默认凭证链。

1. 从 `SelectionConfigPath` 读取 CLI 配置；未设置时依次使用 `ConfigPath`、`BYTEPLUS_CLI_CONFIG_FILE`、
   `~/.byteplus/config.json`。文件不存在、无法读取、为空或不是合法 JSON 时
   视为没有任何 profile（与 `bp` 一致：`bp` 会忽略无法加载的配置）。
2. `Profile` 去除首尾空白后非空时，该 profile 必须存在，否则返回错误
   `profile "<name>" not found`。
3. 否则 profile 名取配置中的 `current`，为空时取第一个非空的
   `BYTEPLUS_PROFILE` / `BYTEPLUS_CLI_PROFILE`。该 profile 存在则使用；
   不存在则使用默认凭证链（不报错）。
4. 选中 profile 时，以显式传入的 profile 名（及 `ConfigPath`）构造 `CliProvider`，
   `BYTEPLUS_ACCESS_KEY` / `BYTEPLUS_SECRET_KEY` 等环境变量不会覆盖该 profile。
5. 未选中 profile 时：`BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS=true` 则返回错误，
   否则使用 `defaults.NewDefaultCredentialProvider()`。

`Persist: true` 使用 `clicreds.NewPersistentCliProvider`，刷新后的 console-login / SSO
token 会按共享缓存协议写回 token 缓存（见[运行时刷新行为](#运行时刷新行为sso--console-login)）；
默认 `false` 只在内存中刷新。返回的 `CredentialSelection` 包含 `ProfileName`、
`Source`（`CredentialSource*` 常量之一：`explicit`、`current`、`env:BYTEPLUS_PROFILE`、
`env:BYTEPLUS_CLI_PROFILE`、`default-chain`）、解析后的 `ConfigPath`、`DefaultChain`
以及实际使用的 `CliProvider`（默认凭证链时为 nil）。构造时不会获取凭证，首次使用时才解析。
`defaults.SelectCliProfile` 只执行第 1–3 步（不创建 provider，也不检查
`BYTEPLUS_DISABLE_DEFAULT_CREDENTIALS`），可用于提前校验 `--profile` 等参数。
设置 `SelectionConfigPath` 时，从该文件（而不是 `ConfigPath`）选择 profile，CLI provider
仍使用 `ConfigPath`（为空时依次为 `BYTEPLUS_CLI_CONFIG_FILE`、`~/.byteplus/config.json`）；
`bp` 用它从自身固定的配置文件选择 profile。`CredentialSelection.ConfigPath` 为选择时读取的文件。

实现见 [`cli_or_default.go`](https://github.com/byteplus-sdk/byteplus-go-sdk-v2/blob/master/byteplus/defaults/cli_or_default.go)。

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/defaults"
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	creds, selection, err := defaults.NewCliOrDefaultCredentials(defaults.CliOrDefaultOptions{
		Profile: "", // 可选，例如 --profile 参数的值
	})
	if err != nil {
		panic(err)
	}
	_ = selection // selection.ProfileName / selection.Source / selection.DefaultChain

	config := byteplus.NewConfig().
		WithRegion("ap-southeast-1").
		WithCredentials(creds)

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
	_ = sess
}
```

### 共享凭据文件（已废弃 · Deprecated）

> ⚠️ **该方式已废弃，仅保留向后兼容，未来版本可能移除。** 新代码请改用以下任一推荐方式：
> 1. **环境变量**：`BYTEPLUS_ACCESS_KEY` / `BYTEPLUS_SECRET_KEY`（见 [EnvironmentVariables-zh.md](EnvironmentVariables-zh.md)）
> 2. **CLI 配置文件**：`~/.byteplus/config.json`（参见上文 *CLI 配置文件凭证提供者*）
> 3. **默认凭证链**：不显式配置时由 SDK 自动发现（参见上文 *默认凭证提供者*）

`~/.byteplus/credentials` 共享凭据文件（INI 格式，AWS 风格）继续支持，路径与字段语义未变。在新的默认凭证链中，该文件不再作为独立 provider 出现，而是由 `session` 层的 `sharedConfig` 解析路径处理——老用户的代码无需任何改动即可继续使用。

注意：本文件与 CLI 凭证文件 `~/.byteplus/config.json`（JSON 格式，由 byteplus-cli 写入）**是两套独立体系**。

```ini
# ~/.byteplus/credentials
[default]
byteplus_access_key_id = AK_DEFAULT
byteplus_secret_access_key = SK_DEFAULT

[prod]
byteplus_access_key_id = AK_PROD
byteplus_secret_access_key = SK_PROD
```

```go
package main

import (
	"github.com/byteplus-sdk/byteplus-go-sdk-v2/byteplus/session"
)

func main() {
	// 显式选择 [prod] profile
	sess, err := session.NewSessionWithOptions(session.Options{
		Profile: "prod",
	})
	if err != nil {
		panic(err)
	}
}
```

加载行为：

- 不传 `Options.Profile` 时，若该文件存在且有可用 profile，会被自动加载（与 master 行为一致）；找不到则继续走默认凭证链兜底。
- 显式传 `Options{Profile: "prod"}` 但文件中找不到 `prod` section → `creds.Get()` 返回 `failed to load profile, prod.`，**不会**静默回落到默认凭证链，避免误用其他身份。

---

[← 概览](0-Overview-zh.md) | 访问凭据[(English)](1-Credentials.md) | [Endpoint 配置 →](2-Endpoint-zh.md)
