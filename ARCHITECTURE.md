# 短链服务架构分析

## 一、整体架构分层

整个后端采用了典型的 **五层架构**（从外到内）：

```
┌─────────────────────────────────────────┐
│              cmd/main                   │  启动层：依赖注入、路由注册、信号处理
├─────────────────────────────────────────┤
│         middleware (认证)                │  中间件层：API Key 鉴权
├─────────────────────────────────────────┤
│            handler                      │  HTTP 层：路由、参数校验、响应封装
├─────────────────────────────────────────┤
│            service                      │  业务层：核心业务逻辑编排
├─────────────────────────────────────────┤
│         counter / shortener             │  策略层：计数器、短码生成策略（可插拔）
├─────────────────────────────────────────┤
│              repo                       │  数据访问层：PostgreSQL 操作
└─────────────────────────────────────────┘
```

### 各层职责

| 层级 | 目录 | 主要职责 |
|------|------|---------|
| 启动层 | `cmd/server/main.go` | 初始化配置、DB/Redis 连接、依赖装配、路由注册、优雅退出 |
| 中间件层 | `internal/middleware/` | API Key 认证中间件 |
| HTTP 层 | `internal/handler/` | 路由注册、请求参数校验、HTTP 响应封装 |
| 业务层 | `internal/service/` | 核心业务逻辑，协调 repo、counter、shortener |
| 策略层 | `internal/shortener/` `internal/counter/` | 短码生成算法（接口抽象）、点击计数（Redis + 异步刷盘） |
| 数据层 | `internal/repo/` | PostgreSQL 数据访问，接口抽象 |

---

## 二、三条核心调用链

### 1. 创建短链：`POST /api/links`

```
HTTP Request
     ↓
[middleware.APIKeyAuth] 校验 X-API-Key
     ↓
[handler.Create] 解析 JSON → 校验 long_url / user_id
     ↓
[service.Create]
  ├─ 先查 repo.FindByUserAndLongURL：同一用户同一长链直接复用
  ├─ 调用 shortener.Generator.Generate 生成短码
  ├─ repo.Create：写入 PostgreSQL
  └─ counter.SetIfNotExists：初始化 Redis 计数 key
     ↓
HTTP 201 Created
```

### 2. 短链跳转：`GET /{code}`

```
HTTP Request
     ↓
[middleware.APIKeyAuth] ⚠️  注意：跳转路径也被要求校验 API Key！
     ↓
[handler.Resolve] 提取 URL 参数 code
     ↓
[service.Resolve]
  ├─ repo.FindByCode：查数据库拿长链
  ├─ repo.IsExpired：检查是否过期（时间 / 点击数上限）
  ├─ counter.Get：从 Redis 取实时点击数
  ├─ repo.IsExpired：二次检查（结合实时点击数判断 max_clicks）
  └─ counter.Incr：Redis 计数 +1（异步刷回 DB）
     ↓
HTTP 302 Redirect → 长链
```

### 3. 查询点击量：`GET /api/links/{code}/stats`

```
HTTP Request
     ↓
[middleware.APIKeyAuth]
     ↓
[handler.Stats] 提取 URL 参数 code
     ↓
[service.Stats]
  ├─ repo.FindByCode：查数据库拿短链元数据
  └─ counter.Get：从 Redis 取实时点击数（失败则回退 DB 里的旧值）
     ↓
HTTP 200 OK → 统计数据（含 expired 标记）
```

---

## 三、短链跳转时序图（Mermaid）

```mermaid
sequenceDiagram
    participant Client as 浏览器
    participant Middleware as APIKeyAuth
    participant Handler as handler.Resolve
    participant Service as service.Resolve
    participant Repo as repo.PgRepo
    participant Counter as counter.Counter
    participant Redis
    participant DB as PostgreSQL

    Client->>Middleware: GET /{code} (带 X-API-Key)
    alt key 有效
        Middleware->>Handler: 放行
        Handler->>Service: Resolve(ctx, code)
        Service->>Repo: FindByCode(code)
        Repo->>DB: SELECT * FROM short_links WHERE code = $1
        DB-->>Repo: 返回 ShortLink
        Repo-->>Service: link
        
        Service->>Service: repo.IsExpired(link, now) — 时间/MaxClicks 初检
        alt 已过期
            Service-->>Handler: ErrExpired
            Handler-->>Client: 410 Gone
        else 未过期
            Service->>Counter: Get(code)
            Counter->>Redis: GET click:{code}
            Redis-->>Counter: 实时点击数
            Counter-->>Service: clickCount
            
            Service->>Service: repo.IsExpired(link, now) — 结合实时计数二次检查
            alt 已达 max_clicks
                Service-->>Handler: ErrExpired
                Handler-->>Client: 410 Gone
            else 可以访问
                Service->>Counter: Incr(code)
                Counter->>Redis: INCR click:{code}
                Redis-->>Counter: 新计数
                Counter->>Counter: pending[code]++ (等待异步 flush)
                Counter-->>Service: ok
                
                Service-->>Handler: longURL
                Handler-->>Client: 302 Redirect → longURL
            end
        end
    else key 无效
        Middleware-->>Client: 401 Unauthorized
    end
```

---

## 四、shortener 生成器分析

### 接口定义

`internal/shortener/generator.go` 中定义了极简单的接口：

```go
type Generator interface {
    Generate(longURL string, userID int64) (string, error)
}
```

### 两种实现对比

| 维度 | Base62Generator | SnowflakeGenerator |
|------|----------------|-------------------|
| 算法 | SHA-256(longURL + userID) 取摘要切片做 base62 映射 | 雪花算法（时间戳 + nodeID + 序列号） |
| 输入敏感 | 依赖 longURL 和 userID | **完全忽略**输入参数 |
| 可预测性 | 同一长链+同一用户→同一短码（可复用） | 单调递增趋势，有规律 |
| 唯一性 | 理论上有哈希碰撞概率 | 同节点内保证唯一 |
| 分布式 | 无需节点协调 | 需要配置不同的 nodeID（0~1023） |
| 长度 | 固定长度（默认 6 位） | 变长（随时间递增） |
| 代码位置 | `internal/shortener/base62.go:21-34` | `internal/shortener/snowflake.go:33-56` |

### 新增"纯随机 6 位大小写字母数字"实现步骤

需要改动 **3 个文件**（按顺序）：

1. **`internal/shortener/` 新增文件**：`random.go`
   - 定义 `RandomGenerator` 结构体
   - 实现 `Generate` 方法：使用 `crypto/rand` 生成 6 位字符
   - 字符集复用 `base62.go` 中的 `base62Chars`
   - 提供 `NewRandomGenerator(codeLen int)` 构造函数

2. **`internal/config/config.go`**
   - 在 `Config` 结构体中增加配置项（可选，如 `RandomCodeLen`）
   - 或直接使用现有的 `Base62CodeLen` 配置

3. **`cmd/server/main.go`**（第 72-81 行的 switch）
   - 在 switch 中增加 case `"random"`
   - 调用 `shortener.NewRandomGenerator(...)`

> 无需改动 service/handler 层，因为它们只依赖 `Generator` 接口。

---

## 五、最容易埋坑的两个地方

### 坑点一：所有路由（包括跳转 `/{code}`）都走了 API Key 认证

**位置**：`cmd/server/main.go:92-95`

```go
mux.Route("/", func(r chi.Router) {
    r.Use(middleware.APIKeyAuth(cfg.APIKeys, "X-API-Key"))  // 根路径全量挂中间件
    h.RegisterRoutes(r)
})
```

`RegisterRoutes` 里注册了 `r.Get("/{code}", h.Resolve)`。也就是说：
- 普通用户点击短链时，浏览器不会携带 `X-API-Key`
- 结果是所有跳转都返回 **401 Unauthorized**，短链根本用不了！

**修复方向**：把路由拆成两组——`/api/*` 走认证，`/{code}` 单独注册不走认证。

---

### 坑点二：点击计数的"缓存 vs DB"一致性问题（双重过期检查也不够）

**位置**：`internal/service/service.go:102-124`（Resolve 方法）

```go
clickCount, _ := s.counter.Get(ctx, code)  // 读 Redis
link.ClickCount = clickCount
if repo.IsExpired(link, time.Now()) { ... }  // 用 Redis 的计数判断 max_clicks
s.counter.Incr(ctx, code)
```

**风险链**：

1. **Redis 挂了/丢数据**：`counter.Get` 返回 0（`redis.Nil` 被吞了），`counter.Incr` 直接报错，短链访问全挂。
2. **进程异常退出**：`counter.pending` 里攒的增量还没 flush 到 DB，点击量永久丢失。
3. **stats 查询的不一致**：`service.Stats` 里 Redis 失败才回退 DB 的旧值，但 **没有把 DB 旧值回填到 Redis**，下次 Resolve 时 `Incr` 会从 0 开始计数，导致点击量回退。
4. **两次过期检查的 gap**：第一次 `IsExpired` 用 DB 旧值，第二次用 Redis 值——如果 Redis 数据丢失，max_clicks 检查可能失效（或者反过来误判）。

**改进方向**：
- `Incr` 失败时回退到直接写 DB（降级）
- flush 时用事务保证原子性
- 进程退出前强制 flush（注册 shutdown hook）
- stats 查询时如果 Redis 为空，把 DB 的值回填到 Redis
