# short-service

短链服务后端，基于 Go 1.21+ / chi / pgx / Redis 构建。

## 项目结构

```
├── cmd/server/main.go        # 启动入口
├── internal/
│   ├── config/               # 环境变量配置加载
│   ├── handler/              # HTTP handler（chi 路由绑定）
│   ├── middleware/            # API Key 鉴权中间件
│   ├── model/                # 数据模型
│   ├── repo/                 # pgx 数据访问层 + 过期判断逻辑
│   ├── service/              # 业务逻辑层
│   ├── shortener/            # 短码生成器（接口 + base62 / snowflake）
│   └── counter/              # Redis 原子计数 + 异步回写 Postgres
├── migrations/               # SQL 迁移脚本
├── Dockerfile
├── docker-compose.yml
└── go.mod
```

## 快速启动

```bash
docker compose up -d
```

服务将在 `http://localhost:8080` 启动。

## 环境变量

| 变量名 | 默认值 | 说明 |
|--------|--------|------|
| HTTP_PORT | 8080 | HTTP 监听端口 |
| PG_DSN | postgres://short:short@localhost:5432/short?sslmode=disable | Postgres 连接串 |
| REDIS_ADDR | localhost:6379 | Redis 地址 |
| REDIS_PASSWORD | | Redis 密码 |
| REDIS_DB | 0 | Redis 数据库编号 |
| GENERATOR_TYPE | base62 | 短码生成器类型（base62 / snowflake）|
| BASE62_CODE_LEN | 6 | base62 模式短码长度 |
| SNOWFLAKE_NODE_ID | 1 | snowflake 模式节点 ID |
| FLUSH_INTERVAL_SEC | 10 | 点击量回写 Postgres 间隔（秒）|
| API_KEY_* | | 以 API_KEY_ 前缀的环境变量值作为有效 API Key |

## API 接口

| 方法 | 路径 | 入参 | 出参 | 鉴权要求 |
|------|------|------|------|----------|
| POST | `/api/links` | JSON Body: `{ "long_url": "string", "user_id": int64, "expires_at?": "RFC3339", "max_clicks?": int64 }` | `{ "id", "code", "long_url", "user_id", "click_count", "expires_at", "max_clicks", "created_at" }` | 需要 API Key（Header `X-API-Key` 或 Query `api_key`） |
| GET | `/{code}` | URL Path: `code` | 302 重定向到长 URL | 需要 API Key |
| GET | `/api/links/{code}/stats` | URL Path: `code` | `{ "code", "long_url", "click_count", "created_at", "expires_at", "max_clicks", "expired" }` | 需要 API Key |
| DELETE | `/api/links/user/{userID}` | URL Path: `userID` | `{ "deleted": int64 }` | 需要 API Key |

### 接口详细说明

**POST /api/links** — 创建短链

- 同一用户对同一长 URL 重复创建会返回已有短码，不重复生成
- `expires_at` 和 `max_clicks` 为可选参数，设置了到期或点击次数达到上限后短链失效

**GET /{code}** — 短链跳转

- 有效短链返回 302 + Location 头跳转到长 URL
- 短链不存在返回 404
- 短链已过期/超点击上限返回 410
- 每次访问 Redis 原子自增计数，异步回写 Postgres

**GET /api/links/{code}/stats** — 查询统计

- 返回点击量（优先取 Redis 缓存值）、创建时间、过期状态等

**DELETE /api/links/user/{userID}** — 批量删除

- 删除指定用户创建的所有短链，返回删除条数

## 短码生成器

通过 `GENERATOR_TYPE` 环境变量切换：

- **base62**：对 `longURL + userID` 做 SHA-256，取前 N 位映射为 base62 字符。确定性输出，同用户同 URL 生成相同短码
- **snowflake**：Snowflake ID 转 base62，全局递增且唯一，不依赖 URL 内容

两种实现均实现 `shortener.Generator` 接口，可按需扩展。

## 单元测试

```bash
go test ./internal/shortener/ ./internal/repo/ -v
```

覆盖：
- base62 生成器：长度校验、确定性、不同用户/URL 隔离、自定义长度
- snowflake 生成器：格式校验、唯一性、并发安全、非法节点 ID
- 过期判断：时间过期、点击上限过期、双约束组合、边界值
# short-service-understand
