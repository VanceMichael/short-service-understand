# 短链服务架构分析

## 一、整体架构分层

本项目是一个基于 **Go 1.21+** 的短链生成与跳转服务，使用 **chi/v5** 作为 HTTP 路由框架，**PostgreSQL** 做持久化存储，**Redis** 做点击计数缓存。

整体采用经典的四层分层架构：

```
┌─────────────────────────────────────────────┐
│              cmd/server/main.go              │  入口层：初始化依赖、组装对象、启动 HTTP Server
├──────────────┬──────────────────────────────┤
│   handler/   │  HTTP 处理层                   │  路由注册、请求解析、响应序列化、HTTP 错误码映射
├──────────────┼──────────────────────────────┤
│   service/   │  业务逻辑层                    │  核心业务编排（创建、跳转、统计、过期判断）
├──────────────┼──────────────────────────────┤
│    repo/     │  数据访问层（Repository）       │  PostgreSQL 的 CRUD 封装，定义 Repo 接口
├──────────────┼──────────────────────────────┤
│  shortener/  │  短码生成器层（策略模式）         │  Generator 接口 + base62 / snowflake 实现
│  counter/    │  点击计数器层（Redis 缓存 + 异步回刷） │  Redis 计数 + 定时批量回写 PG
│  model/      │  领域模型                       │  ShortLink 结构体定义
│  config/     │  配置管理                       │  环境变量加载
│ middleware/  │  中间件                         │  API Key 认证
└──────────────┴──────────────────────────────┘
```

### 各层职责

| 层 | 目录 | 职责 |
|---|---|---|
| **入口层** | `cmd/server/` | `main.go` 负责连接 PG / Redis、选择 Generator 实现、组装 `repo → counter → service → handler` 依赖链、注册路由、启动 Server |
| **Handler 层** | `internal/handler/` | 解析 HTTP 请求参数（JSON body、URL param），调用 Service 方法，把业务错误映射为 HTTP status code，返回 JSON |
| **Service 层** | `internal/service/` | 编排核心流程：查重 → 生成短码 → 写库；校验过期 → 计数 → 返回长链。不关心 HTTP 和 SQL 细节 |
| **Repo 层** | `internal/repo/` | 定义 `Repo` 接口（Create / FindByCode / FindByUserAndLongURL / IncrClickCount / DeleteByUserID），当前唯一实现是 `pgRepo`，直接操作 pgxpool |
| **Shortener 层** | `internal/shortener/` | `Generator` 接口只有 `Generate(longURL, userID) (code, error)` 一个方法，可插拔的短码生成策略 |
| **Counter 层** | `internal/counter/` | 用 Redis `click:{code}` 做 Incr 计数，同时维护一个内存 `pending map`，定时 flush 到 PG |

---

## 二、三条核心调用链

### 2.1 创建短链 — `POST /api/links`

```
Client ──POST /api/links {long_url, user_id}──▶ Handler.Create
                                              │
                                              ▼
                                         Service.Create
                                              │
                                    ┌─────────┼─────────┐
                                    ▼                     ▼
                              repo.FindByUser      gen.Generate
                              AndLongURL           (base62/snowflake)
                              (PG 查重)            (生成本地短码)
                                    │                     │
                                    ▼                     ▼
                               已存在？──是──▶ 直接返回已有 link
                                    │否
                                    ▼
                              repo.Create (INSERT INTO PG)
                                    │
                                    ▼
                              counter.SetIfNotExists (SETNX Redis)
                                    │
                                    ▼
                              返回 {code, long_url} JSON
```

关键细节：
- **去重逻辑**：先按 `(user_id, long_url)` 查一次 DB，如果已存在就直接返回旧记录，不会重复生成新 code（`service.go:38-41`）
- **短码生成**：调用 `shortener.Generator.Generate()`，根据配置走 base62 或 snowflake
- **双写**：写 PG 之后立刻在 Redis 里 `SetNX` 初始化计数为 0

---

### 2.2 点击跳转 — `GET /{code}`

```
Client ──GET /abc123──▶ Handler.Resolve
                           │
                           ▼
                      Service.Resolve
                           │
                           ▼
                 repo.FindByCode (SELECT FROM PG WHERE code=?)
                           │
                           ▼
                repo.IsExpired? (过期时间 / 最大点击数)
                           │
                  ┌─────────┴─────────┐
                  ▼ 是                  ▼ 否
             返回 ErrExpired      counter.Get (GET Redis click:code)
                                       │
                                       ▼
                                更新 link.ClickCount
                                       │
                                       ▼
                          repo.IsExpired? 第二次检查（用 Redis 最新值）
                                       │
                              ┌─────────┴─────────┐
                              ▼ 是                  ▼ 否
                        返回 ErrExpired     counter.Incr (INCR Redis)
                                                   │
                                                   ▼
                                          返回 long_url
                                          ──302 Redirect──▶ Client
```

关键细节：
- **两次过期检查**：第一次用 DB 存的 `click_count` 检，第二次用 Redis 最新的值再检一遍（`service.go:112-117`）
- **计数器自增**：每次 Resolve 都在 Redis 上 INCR，同时往内存 pending map 里记一笔，等定时任务 batch 回写到 PG

---

### 2.3 查询点击量 — `GET /api/links/{code}/stats`

```
Client ──GET /api/links/abc123/stats──▶ Handler.Stats
                                      │
                                      ▼
                                 Service.Stats
                                      │
                                      ▼
                       repo.FindByCode (SELECT FROM PG)
                                      │
                                      ▼
                            counter.Get (GET Redis click:code)
                                      │
                              ┌───────┴───────┐
                              ▼ Redis 有值     ▼ Redis 无值(Nil)
                             用 Redis 值      fallback 到 link.ClickCount (DB值)
                                      │
                                      ▼
                              返回 {code, long_url, click_count, ...}
```

关键细节：
- **读取合并**：优先读 Redis，如果 Redis 里没有这个 key（可能还没被点过或 key 过期了），fallback 到 PG 里存的值（`service.go:86-89`）

---

### 2.4 Mermaid 时序图 — 创建短链调用链

下面这张图可以直接贴到 PPT 或 Markdown 支持渲染的地方：

```mermaid
sequenceDiagram
    participant C as 客户端
    participant H as Handler.Create
    participant S as Service.Create
    participant R as Repo (PG)
    participant G as Generator
    participant K as Counter (Redis)

    C->>H: POST /api/links<br/>{"long_url":"https://example.com","user_id":1}
    H->>H: 解析 JSON 校验必填字段
    H->>S: Create(ctx, params)

    S->>R: FindByUserAndLongURL(1, url)
    R-->>S: nil (未命中去重)

    S->>G: Generate(url, userID)
    Note right of G: base62: SHA256(url+userID) → 截取 N 位<br/>snowflake: 时间戳+节点ID+序列号 → base62编码
    G-->>S: "aB3xK9"

    S->>R: INSERT INTO short_links(...)
    R-->>S: OK

    S->>K: SetIfNotExists("aB3xK9", 0)
    Note right of K: Redis SETNX click:aB3xK9 = 0
    K-->>S: OK

    S-->>H: &ShortLink{Code:"aB3xK9", ...}
    H-->>C: 201 Created<br/>{"code":"aB3xK9","long_url":"https://example.com",...}
```

---

## 三、Shortener 生成器接口分析

### 3.1 接口定义

```go
// internal/shortener/generator.go
type Generator interface {
    Generate(longURL string, userID int64) (string, error)
}
```

接口极其精简——只暴露一个方法。在 `main.go:72-81` 通过环境变量 `GENERATOR_TYPE` 选择实现：

| 值 | 实现类 | 构造方式 |
|---|---|---|
| `"base62"` (默认) | `Base62Generator` | `NewBase62Generator(codeLen)` |
| `"snowflake"` | `SnowflakeGenerator` | `NewSnowflakeGenerator(nodeID)` |

### 3.2 Base62 vs Snowflake 对比

| 维度 | **Base62Generator** | **SnowflakeGenerator** |
|---|---|---|
| **算法本质** | **哈希派生**：对 `(longURL + userID)` 做 SHA256，截取前 `codeLen*2` 字节，每两字节取模 62 映射到字符集 | **全局唯一 ID**：经典雪花算法，`(时间戳 - epoch) << 22 \| nodeID << 12 \| seq`，结果做 base62 编码 |
| **输入敏感性** | ✅ 同一用户同一 URL 永远产出同一个 code（确定性） | ❌ 完全忽略入参（`Generate` 的两个参数都是 `_`），每次都产不同 code |
| **code 长度** | 固定长度（默认 6，最小 4） | 不固定，随 ID 增长而变长（约 6~11 位） |
| **冲突概率** | ⚠️ 理论存在 hash collision（SHA256 截取 + 取模），6 位约 62^6 ≈ 568 亿空间但取模操作引入偏差 | ❌ 雪花算法保证单节点内全局唯一（前提时钟不回拨） |
| **有序性** | ❌ 无序（hash 结果看起来随机） | ✅ 大致有序（含时间戳分量） |
| **可预测性** | 同一输入可预测输出 | 不可预测 |
| **依赖外部状态** | 无状态，纯函数 | 有状态：内部维护 `lastStamp` + `seq`，需要互斥锁 |
| **适用场景** | 需要对相同 URL 复用短码、节省存储空间 | 需要绝对唯一性、高并发写入、不介意 code 变长 |

**核心差异一句话总结**：Base62 是"同 URL 同 code"的哈希方案（省空间但有碰撞风险）；Snowflake 是"每次都唯一 ID"的自增方案（绝对唯一但 code 不定长且无复用能力）。

### 3.3 新增"纯随机 6 位大小写字母数字混合"实现

假设新实现叫 `RandomGenerator`，按顺序需要改动/新建以下文件：

#### 步骤 1：新建实现文件
📄 **`internal/shortener/random.go`**（新文件）

需要做的事：
- 定义 `RandomGenerator` 结构体，包含 `codeLen int` 字段和 `rng *rand.Rand`
- 实现 `func NewRandomGenerator(codeLen int) *RandomGenerator`
- 实现 `Generate(longURL, userID)` 方法：
  - 字符集定义为 `0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz`（62 个字符）
  - 每次 Generate 循环 6 次，从字符集中随机取一个字符拼接成 code
  - 注意：忽略入参 `longURL` 和 `userID`（类似 snowflake 的行为）

#### 步骤 2：在 main.go 注册新分支
📄 **`cmd/server/main.go:73-81`**

在 `switch cfg.GeneratorType` 的 case 列表中新增一个 `"random"` 分支：

```go
case "random":
    gen = shortener.NewRandomGenerator(6)
```

#### 步骤 3：（可选但推荐）新建单元测试
📄 **`internal/shortener/random_test.go`**（新文件）

验证：
- 生成的 code 长度为 6
- 所有字符都在合法字符集内
- 连续生成多个 code 彼此不重复（抽样验证即可，不用穷举）

#### 总结：改动清单

| 序号 | 文件 | 操作 | 说明 |
|------|------|------|------|
| 1 | `internal/shortener/random.go` | **新建** | RandomGenerator 实现体 |
| 2 | `cmd/server/main.go` | **修改** | switch 增加 `"random"` case |
| 3 | `internal/shortener/random_test.go` | **新建（推荐）** | 单元测试 |

不需要改动的文件：
- ❌ `generator.go` — 接口已经满足，无需变更
- ❌ `service.go` — 只依赖接口类型，不依赖具体实现
- ❌ `config.go` — 如果不需要额外配置项就不用改（codeLen 可以硬编码 6）

> **⚠️ 注意**：纯随机 6 位 62 进制字符的空间是 62^6 ≈ 56.8 亿，但在高并发下碰撞概率需要用生日悖论评估。如果日创建量很大，建议加碰撞重试循环或增加长度。

---

## 四、两个值得注意的潜在坑

### 坑点 ①：Resolve 里的"先读后增"竞态条件 + MaxClicks 过期判断

位置：`internal/service/service.go:102-124`

```go
func (s *Service) Resolve(ctx context.Context, code string) (string, error) {
    link, err := s.repo.FindByCode(ctx, code)        // ① 从 DB 读
    // ...
    if repo.IsExpired(link, time.Now()) { return "", ErrExpired }  // ② 第一次过期检查（用 DB 的 click_count）

    clickCount, _ := s.counter.Get(ctx, code)          // ③ 从 Redis 读最新计数
    link.ClickCount = clickCount

    if repo.IsExpired(link, time.Now()) { return "", ErrExpired }  // ④ 第二次过期检查（用 Redis 值）

    if _, err := s.counter.Incr(ctx, code); err != nil { ... }     // ⑤ Redis INCR

    return link.LongURL, nil                                     // ⑥ 返回并跳转
}
```

**问题在哪：**

1. **③→⑤ 之间存在 TOCTOU 竞态窗口**：`Get` 读到的计数和 `Incr` 自增之间没有原子保护。在高并发场景下，两个请求可能同时读到 `click_count = 99`（MaxClicks=100），都通过第 ④ 步的过期检查，然后各自执行 `Incr`，最终变成 101，超了上限才被下一次请求拦截——也就是**多放行了 1 个请求**。

2. **MaxClicks 过期判断用的是"旧值放行"语义**：代码的逻辑是"当前还没到上限就让你过"，而不是"increment 之后如果超了就不让过"。这意味着 `max_clicks` 实际上是"软限制"，最多多放行 `并发数-1` 个请求。

3. **第二次 IsExpired 检查的必要性存疑**：第一次检查用 DB 值，第二次用 Redis 值。如果两者差距很大，确实能更精确判断；但如果 Redis 还没 flush 过，Redis 值反而可能比 DB 小（因为 flush 才会把增量写回去），这时候第二次检查可能比第一次更宽松。

**建议改进方向：**
- 如果 MaxClicks 必须严格守界，考虑用 Redis Lua 脚本做 `get + compare + incr` 的原子操作
- 或者接受这是"尽力而为"的限制，在文档里明确说明允许少量超限

---

### 坑点 ②：Counter 异步回写失败时的"数据丢失"风险

位置：`internal/counter/counter.go:71-94`

```go
func (c *Counter) flush() {
    c.mu.Lock()
    snapshot := make(map[string]int64, len(c.pending))  // 快照
    for k, v := range c.pending { snapshot[k] = v }
    c.pending = make(map[string]int64)                   // 清空 pending
    c.mu.Unlock()

    for code, delta := range snapshot {
        if err := c.repo.IncrClickCount(ctx, code, delta); err != nil {
            log.Printf("flush click count for %s failed: %v", code, err)
            c.mu.Lock()
            c.pending[code] += delta                      // 失败就塞回 pending
            c.mu.Unlock()
        }
    }
}
```

**问题在哪：**

1. **进程崩溃时丢失数据**：`pending map` 是纯内存结构。如果在两次 flush 间隔之间进程被 kill（OOM kill、部署发布、panic 等），这段时间内积累的所有点击增量全部丢失且无法恢复。默认 `FlushInterval` 是 10 秒，极端情况下最多丢 10 秒的数据。

2. **回写失败的重试只是"推迟"而非"保证成功"**：当 `IncrClickCount` 失败（比如 PG 连接断开、网络抖动），delta 被 re-push 回 `pending`，等待下一个周期再试。但如果 PG 持续不可用（比如主从切换、长时间宕机），pending 会持续膨胀，而且**没有上限保护**——理论上可以无限增长直到 OOM。

3. **flush 本身不是幂等的**：每次 flush 把 snapshot 整批清空后逐条写 PG。如果进程在写到一半时 crash（比如写了 50 条中的 20 条），重启后那 30 条就丢了，而前 20 条已经入库不会重复（因为 pending 已被清空）。这不像 WAL 那样有 exactly-once 语义。

4. **Redis 本身也没有设置 TTL**：看 `Incr` 方法和 `SetIfNotExists` 方法，Redis key `click:{code}` 都是没有过期时间的（TTL 为 0）。如果一个短链很久没人点了，它的 Redis 计数 key 会永远占用内存。虽然单个 key 很小，但如果短链总量大（百万级），这些废弃 key 也是一笔资源开销。

**建议改进方向：**
- 对关键场景考虑将 `Incr` 改为同步写 PG（牺牲一点延迟换强一致性）
- 或者给 pending 加容量上限 + 溢出时写本地磁盘/WAL 做持久化
- Redis key 设置合理的 TTL（比如匹配 `expires_at` 时间）
- 在 flush 失败超过 N 次后触发告警，而不是静默重试

---

## 五、附录：项目文件清单

| 文件 | 行数 | 说明 |
|------|------|------|
| `cmd/server/main.go` | 123 | 入口：依赖注入、路由注册、Server 启动/优雅关闭 |
| `internal/config/config.go` | 73 | 环境变量加载，支持 API_KEY_ 前缀的多 key |
| `internal/handler/handler.go` | 123 | 4 个 HTTP handler：Create / Stats / Resolve / DeleteByUser |
| `internal/middleware/auth.go` | 19 | API Key 认证中间件（Header + Query 双通道） |
| `internal/service/service.go` | 128 | 核心业务逻辑 |
| `internal/repo/repo.go` | 91 | Repo 接口 + pgRepo 实现 + IsExpired 工具函数 |
| `internal/counter/counter.go` | 95 | Redis 计数 + 内存 pending + 定时 flush |
| `internal/shortener/generator.go` | 4 | Generator 接口定义 |
| `internal/shortener/base62.go` | 35 | SHA256 hash → base62 截取实现 |
| `internal/shortener/snowflake.go` | 72 | 雪花算法 + base62 编码实现 |
| `internal/model/shortlink.go` | 14 | ShortLink 领域模型 |
| `migrations/001_init.sql` | 13 | DDL：建表 + 索引 |
