# 短链服务架构分析

## 一、后端分层架构

整个后端采用经典的 **5 层架构**，各层职责清晰：

### 1. Handler 层（HTTP 接口层）
- **位置**：`internal/handler/handler.go`
- **职责**：
  - 定义 HTTP 路由绑定（chi router）
  - 处理请求参数解析与校验
  - 统一响应格式（JSON / 重定向 / 错误码）
  - 调用 Service 层执行业务逻辑

### 2. Service 层（业务逻辑层）
- **位置**：`internal/service/service.go`
- **职责**：
  - 核心业务逻辑编排
  - 业务规则校验（如重复创建、过期判断）
  - 协调 Repo、Shortener、Counter 各组件
  - 定义业务错误（ErrNotFound / ErrExpired 等）

### 3. Repo 层（数据访问层）
- **位置**：`internal/repo/repo.go`
- **职责**：
  - 定义数据库操作接口（Repo interface）
  - Postgres CRUD 实现（pgx 驱动）
  - 数据模型与数据库表映射
  - 通用工具方法（如 `IsExpired` 过期判断）

### 4. Shortener 层（短码生成器）
- **位置**：`internal/shortener/`
- **职责**：
  - 定义 `Generator` 接口抽象
  - 提供多种短码生成算法实现（base62 / snowflake）
  - 可插拔设计，便于扩展新算法

### 5. Counter 层（计数服务）
- **位置**：`internal/counter/counter.go`
- **职责**：
  - Redis 原子计数（INCR 命令）
  - 点击量异步回写 Postgres
  - 内存 pending map 缓存待刷数据
  - 定时 flush 循环（默认 10 秒）

---

## 二、核心调用链分析

### 1. 创建短链调用链（POST /api/links）

**请求流程**：

```
HTTP Request
    ↓
chi Router (路由匹配)
    ↓
APIKeyAuth 中间件 (鉴权)
    ↓
Handler.Create (参数解析校验)
    ↓
Service.Create
    ├─→ Repo.FindByUserAndLongURL (查重：同用户同URL直接返回)
    ├─→ Shortener.Generate (生成短码)
    ├─→ Repo.Create (写入 Postgres)
    └─→ Counter.SetIfNotExists (初始化 Redis 计数)
    ↓
HTTP Response (201 Created)
```

**关键代码点**：
- `handler.go:39-59` - 请求处理入口
- `service.go:37-67` - 业务逻辑核心
- `repo.go:49-58` - 重复创建检测
- `shortener/` - 短码生成算法

---

### 2. 短链跳转调用链（GET /{code}）

**请求流程**：

```
HTTP Request
    ↓
chi Router (路由匹配)
    ↓
APIKeyAuth 中间件 (鉴权)
    ↓
Handler.Resolve (提取 code 参数)
    ↓
Service.Resolve
    ├─→ Repo.FindByCode (查 DB 取长链接)
    ├─→ 检查过期（时间过期 / 点击数超限）
    ├─→ Counter.Get (取 Redis 当前计数)
    ├─→ 再次检查过期（点击数可能超限）
    └─→ Counter.Incr (Redis 原子自增，异步回写 DB)
    ↓
HTTP 302 Redirect (Location: long_url)
```

**关键代码点**：
- `handler.go:81-102` - 跳转处理
- `service.go:102-124` - 解析与过期判断
- `counter.go:34-46` - Redis 原子计数
- `counter.go:62-94` - 异步 flush 循环

---

### 3. 查询点击量调用链（GET /api/links/{code}/stats）

**请求流程**：

```
HTTP Request
    ↓
chi Router (路由匹配)
    ↓
APIKeyAuth 中间件 (鉴权)
    ↓
Handler.Stats (提取 code 参数)
    ↓
Service.Stats
    ├─→ Repo.FindByCode (查 DB 取链接信息)
    └─→ Counter.Get (优先取 Redis 实时计数，失败回退 DB)
    ↓
HTTP Response (统计 JSON)
```

**关键代码点**：
- `handler.go:62-79` - 统计接口
- `service.go:80-100` - 数据组装
- `counter.go:48-55` - 计数读取降级策略

---

## 三、短链跳转时序图（Mermaid）

```mermaid
sequenceDiagram
    participant Client as 浏览器
    participant Middleware as APIKeyAuth
    participant Handler as Handler.Resolve
    participant Service as Service.Resolve
    participant Repo as Repo(Postgres)
    participant Counter as Counter(Redis)

    Client->>Middleware: GET /{code}
    Middleware->>Middleware: 校验 X-API-Key
    alt 鉴权失败
        Middleware-->>Client: 401 Unauthorized
    else 鉴权通过
        Middleware->>Handler: 转发请求
        Handler->>Service: Resolve(code)
        
        Service->>Repo: FindByCode(code)
        alt 短链不存在
            Repo-->>Service: error
            Service-->>Handler: ErrNotFound
            Handler-->>Client: 404 Not Found
        else 短链存在
            Repo-->>Service: ShortLink
            Service->>Service: 检查过期(时间/点击数)
            alt 已过期
                Service-->>Handler: ErrExpired
                Handler-->>Client: 410 Gone
            else 未过期
                Service->>Counter: Get(code)
                Counter-->>Service: currentClickCount
                Service->>Service: 更新 clickCount
                Service->>Service: 再次检查过期
                alt 点击数超限
                    Service-->>Handler: ErrExpired
                    Handler-->>Client: 410 Gone
                else 可访问
                    Service->>Counter: Incr(code)
                    Counter->>Counter: Redis INCR click:code
                    Counter->>Counter: pending[code]++ (内存)
                    Counter-->>Service: newCount
                    Service-->>Handler: longURL
                    Handler-->>Client: 302 Redirect + Location
                end
            end
        end
    end

    Note over Counter: 后台异步 flush
    loop 每 10 秒
        Counter->>Repo: IncrClickCount(code, delta)
        Repo->>Repo: UPDATE short_links SET click_count = click_count + delta
    end
```

---

## 四、Shortener 生成器分析

### 接口定义

```go
// internal/shortener/generator.go
type Generator interface {
    Generate(longURL string, userID int64) (string, error)
}
```

### Base62 vs Snowflake 对比

| 维度 | Base62 Generator | Snowflake Generator |
|------|------------------|---------------------|
| **实现文件** | `base62.go` | `snowflake.go` |
| **算法原理** | SHA-256(longURL + userID) → 取前 N 字节 → base62 映射 | 雪花算法（时间戳+节点ID+序列号）→ base62 编码 |
| **确定性** | 确定性：同用户同 URL 生成相同短码 | 非确定性：每次调用生成全局唯一 ID |
| **输入依赖** | 依赖 longURL 和 userID | 不依赖输入参数（忽略两个参数） |
| **唯一性保证** | 哈希碰撞概率低，但理论上可能重复 | 严格全局唯一（配置正确前提下） |
| **并发安全** | 无锁，纯计算 | 有 mutex 锁保护 |
| **可排序** | 不可排序 | 按时间递增有序 |
| **长度** | 可配置（默认 6 位） | 动态长度（约 8-9 位） |
| **分布式** | 无需配置 | 需配置 nodeID（0-1023），避免冲突 |
| **适用场景** | 希望同链接复用短码、节省存储空间 | 高并发、分布式部署、需全局唯一 |

### 添加「纯随机 6 位大小写字母数字混合」实现

按顺序需要修改以下 **3 个文件**：

#### 1. `internal/shortener/random.go` - 新建文件
创建新的生成器实现：

```go
package shortener

import (
    "crypto/rand"
    "math/big"
)

type RandomGenerator struct {
    codeLen int
}

func NewRandomGenerator(codeLen int) *RandomGenerator {
    if codeLen < 4 {
        codeLen = 6
    }
    return &RandomGenerator{codeLen: codeLen}
}

func (g *RandomGenerator) Generate(_ string, _ int64) (string, error) {
    code := make([]byte, g.codeLen)
    for i := range code {
        n, err := rand.Int(rand.Reader, big.NewInt(62))
        if err != nil {
            return "", err
        }
        code[i] = base62Chars[n.Int64()]
    }
    return string(code), nil
}
```

#### 2. `internal/config/config.go` - 配置扩展
在 `Config` 结构体添加配置项（可选）：

```go
type Config struct {
    // ... 现有字段
    RandomCodeLen int  // 添加
}

// Load() 函数中添加默认值
c.RandomCodeLen = getEnvInt("RANDOM_CODE_LEN", 6)
```

#### 3. `cmd/server/main.go` - 工厂注册
在 main 函数的 generator switch 中添加新分支：

```go
var gen shortener.Generator
switch cfg.GeneratorType {
case "snowflake":
    gen, err = shortener.NewSnowflakeGenerator(cfg.SnowflakeNodeID)
    if err != nil {
        log.Fatalf("create snowflake generator: %v", err)
    }
case "random":  // 新增分支
    gen = shortener.NewRandomGenerator(cfg.RandomCodeLen)
default:
    gen = shortener.NewBase62Generator(cfg.Base62CodeLen)
}
```

**使用方式**：设置环境变量 `GENERATOR_TYPE=random` 即可启用。

---

## 五、代码埋坑点分析

### 坑点 1：Redis 异步回写的数据一致性问题

**位置**：`internal/counter/counter.go:62-94`

**问题描述**：

1. **数据丢失风险**：服务异常退出（如 kill -9、panic）时，`pending` map 中未 flush 的点击量永久丢失
2. **Redis 与 DB 不一致**：Redis 是真实计数，DB 是延迟快照，Stats 接口做了降级但 Create 接口未同步
3. **重试机制不足**：flush 失败只放回 pending，但下次 flush 时如果又失败会累加，没有指数退避或告警
4. **内存泄漏隐患**：如果 DB 长时间不可用，pending map 会无限增长

**风险场景**：
- 大促期间点击量突增，DB 写入延迟 → flush 积压 → 重启丢失
- 运营查统计用 DB 数据做报表，发现与实际不符

**改进建议**：
- 优雅关闭时强制 flush 一次
- pending map 设大小上限，超限时同步写入
- flush 失败告警 + 指数退避重试
- 定期全量校准（Redis → DB）

---

### 坑点 2：短码与 API 路径冲突 + 路由优先级问题

**位置**：`internal/handler/handler.go:22-27` + `cmd/server/main.go:92-95`

**问题描述**：

当前路由注册：
```go
r.Post("/api/links", h.Create)
r.Get("/api/links/{code}/stats", h.Stats)
r.Delete("/api/links/user/{userID}", h.DeleteByUser)
r.Get("/{code}", h.Resolve)  //  catch-all 路由
```

1. **路径冲突风险**：
   - 如果生成的短码恰好是 `api`，访问 `/api` 会命中 Resolve 而非 404
   - 虽然 chi 路由是精确匹配优先，但如果短码长度与 API 路径片段重叠可能产生混淆
   - 更危险：`/api/links/xxx/stats` 格式的短码会被误判为统计接口

2. **DeleteByUser 路径设计问题**：
   - `/api/links/user/{userID}` 中 `user` 是固定字符串，而 `{userID}` 是参数
   - 但 `FindByCode` 可能返回 code 为 "user" 的短链，导致路径语义混淆

3. **鉴权覆盖的隐患**：
   - 所有路由（包括 `/{code}` 跳转）都经过 `APIKeyAuth` 中间件
   - 这意味着**普通用户点击短链也需要 API Key**，不符合短链服务的常规使用场景
   - 这是一个严重的产品设计缺陷！

**风险场景**：
- 用户生成短码 `apilinks123` 没问题，但 `api` / `user` 等特殊单词作为短码会有歧义
- chi 的路由匹配顺序可能在边缘 case 产生意外行为
- 业务方无法直接分享短链给终端用户（因为需要 API Key）

**改进建议**：
```go
// 方案：拆分路由组，区分管理接口和公开接口
mux.Route("/api", func(r chi.Router) {
    r.Use(middleware.APIKeyAuth(...))  // 仅管理接口鉴权
    r.Post("/links", h.Create)
    r.Get("/links/{code}/stats", h.Stats)
    r.Delete("/links/user/{userID}", h.DeleteByUser)
})

mux.Get("/{code}", h.Resolve)  // 跳转接口公开，无需鉴权
```

---

## 六、总结

| 关注点 | 现状评价 |
|--------|----------|
| **架构分层** | 清晰，职责分离合理 |
| **代码质量** | 整体规范，接口抽象良好 |
| **性能设计** | Redis 计数 + 异步回写，高并发友好 |
| **扩展性** | Generator 接口设计优秀，易于扩展 |
| **主要隐患** | 1. 数据一致性（异步回写） 2. 路由设计（鉴权范围/路径冲突） |
| **测试覆盖** | 核心模块有单测，覆盖较合理 |
