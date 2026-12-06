# RibbonRelay

手工织带工坊的离散织稿服务。用色经、色纬和组织格写稿，编译成可连续操作的挑经动作。每道纬包含抬下动作、梭行方向和纬色。独立校样会按实际动作重建织纹，指出结构或颜色偏差，并标出过长的纵向浮线。改幅保留指定固定点，可直接编织新窗口。

除单段花稿外，服务支持**分段花带**：重复花段前接一次可变长度的引线纹，织够指定朵数后接一次收尾标记；换段时抬经状态与梭位连续保留，引线加长不会改变第一朵花的固定纬色，校样能定位到哪一段、段内哪道纬。

## 启动

需要 Go 1.23 和标准库。应用默认监听本机，工作单保存在当前进程中。一次进程最多打开 64 张工作单。

```sh
go test ./...
go run ./cmd/ribbonrelay
```

## 浏览器工作台

在服务地址的根路径打开工坊。载入示例花稿后可以生成挑线并校样，点击织纹查看经纬坐标、露出的纱线，再打开真实工作单按批确认。改幅台比较两幅校样及保留、加经和裁去区间，接受尺寸后才改写编辑器。花稿册按经手人或标签查找修订，历史版本可送回编辑器；启动参数加 `-catalog data/catalog.json` 时花稿册跨进程保留，实织工作单仍和当前进程绑定。

备纱试算按绝对经纬窗口取色，估算织缩、废料、纬尾和洗后尺寸。线密度与购买价格只计入已知规格的用色，估算表可下载 CSV。色面统计基于真实重放，可以限定一段绝对坐标查看露经和露纬比例及交错频次。两项均从织稿台当前编辑内容读取。

导航中的“花带”是分段花带工作台：在重复花段前接一次可变长度的引线纹，按指定朵数织完主花后接一次收尾标记。编译与校样沿整条花带连续进行，换段保留抬经状态和梭位；引线加长只平移绝对坐标，第一朵花始终从固定配色的组织格开始。校样表逐条标出偏差属于哪一段、段内哪道纬，以及第几朵花的花内第几道。花带工作单复用同一套开单、分批确认和转写接口。

仓库自带 `checks/browser.mjs` 端到端验收：它自动构建并启动服务、用本机 Chromium 走一遍工作台主流程和花带分段场景（含 CDP 篡改编译响应验证定位）。浏览器可用 `CHROMIUM_BIN` 指定启动器路径。

## 试织

在另一终端执行以下命令。新进程的首张工作单是 `band-1`。

```sh
base=http://127.0.0.1:8080/v1
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/band.json "$base/compile"
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/band.json "$base/orders"
curl -fsS -H 'Content-Type: application/json' -d '{"cursor":0,"count":2}' "$base/orders/band-1/advance"
curl -fsS -H 'Content-Type: application/json' -d '{"cursor":2,"count":2}' "$base/orders/band-1/advance"
curl -fsS "$base/orders/band-1/transcript?offset=0&limit=4"
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/resize.json "$base/resize"
```

样例经线从绝对经号 −1 到 3。第一道纬从右到左，抬起 0 和 1 号经，正面依次看到 sand、indigo、linen、sand、sand。第二道沿用抬起的经线，从相反方向投梭。织到两道时可以看到从第 0 纬开始尚未闭合的浮线。下一批第 2 纬换组织，这些跨批浮线随换面而闭合。右侧固定改为三根经时，新窗口保留经号 1 到 3，左侧裁去 −1 和 0 号经，第一道正面变为 linen、sand、sand。

## 花带分段试织

`examples/band-order.json` 是一条三段订单：3 道引线纹（sand，行 `DDDD/DDDD/UUDD`）+ 2 朵 × 每朵 3 道主花（纬色 sand、moss，行 `UUDD/UUDD/DDUU`）+ 2 道收尾标记（scarlet，行 `UDUD/DUDU`），共 11 道纬；共用窗口为绝对经号 −1 至 3，首道梭位 right，`float_limit` 为 1。

```sh
base=http://127.0.0.1:8080/v1
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/band-order.json "$base/band/compile"
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/band-order.json "$base/band/inspect"
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/band-order.json "$base/band/orders"
curl -fsS -H 'Content-Type: application/json' -d '{"cursor":0,"count":3}' "$base/orders/band-1/advance"
curl -fsS "$base/orders/band-1/transcript?offset=0&limit=64"
```

在全新进程中第一张花带单是 `band-1`。花带单与上面普通试织的工作单共用同一个 `band-N` 编号序列；若同一进程先跑过普通试织，花带单编号顺延。

分段规则：一条花带含 1–8 个分段，累计 1–512 道纬。`leader`（引线纹）与 `marker`（收尾标记）各至多一段且只接一次，`flower`（重复花段）按 `flowers` 指定朵数重复，每朵 `flower_picks` 道（为 0 或省略时取该段组织格行数）；三类角色必须按 引线 → 花段 → 标记 排序。另有 `section` 普通块。`kind` 接受中文别名（`引线纹`、`主花`/`重复花段`、`收尾标记` 等），JSON 也接受 `leader`/`flower`/`marker` 简写块和顶层 `flowers`、`flower_picks`。

关键不变量：所有分段共用一个窗口、一份连续抬经状态和一个梭子，编译只在段边界发出相对上一段末尾梭口的抬/降差量，梭向照常逐道交替。每段的组织相位按**段内局部道号** `k` 从 0 取行与纬色（行号和纬色号各自循环），绝对纬号为 `window.first_pick + 段首偏移 + k`。把引线从 3 道改成 6 道后，花段首偏移由 3 变 6，第一朵花第一道仍是主花组织格第一行 `UUDD` 与固定纬色 `sand`，且两版花段的逐格色面完全相同。

定位坐标全部为零基：差异的 `segment` 对象含 `segment_index`（段序号）、`segment`（段名）、`segment_kind`、`segment_pick`（段内道号）；花段额外给 `flower_index`（第几朵，零基）和 `flower_pick`（花内道号，零基）。界面“花位”列把后两者换算成中文序数显示（第 2 朵 · 花内第 2 道）。例如把编译计划第 7 道（绝对纬 7）的 `weft` 改为 `gold` 再送 inspect：该道在主花段内 `k=4`，即第 2 朵（`flower_index=1`）花内第 2 道组织行（`flower_pick=1`）；该行有 3 根下位经应见 `sand`，于是返回 3 条差异，`segment` 均为 `segment_index:1, segment_pick:4, flower_index:1, flower_pick:1`，`expected.color` 为 `sand`、`actual.color` 为 `gold`。`/v1/band/inspect` 的 `segments[]` 同时按段分组，`differences` 为全带扁平列表。

## HTTP 合同

| 方法及路径 | 输入 | 结果 |
|---|---|---|
| GET /healthz | 无 | 进程状态 |
| POST /v1/compile | Job | 可独立重放的 Plan |
| POST /v1/inspect | target 为 Job，observed 为 Plan | 实际色面、格点差异和浮线 |
| POST /v1/resize | job 为 Job，width 为目标经数，anchor 为 left、center 或 right | 幅面变化、改幅计划与校样 |
| POST /v1/orders | Job | 新工作单和初始位置 |
| GET /v1/orders/{id} | 无 | 当前工作边界及未闭合浮线 |
| POST /v1/orders/{id}/advance | cursor 为已确认道数，count 为本次数量 | 挑线批次、校样与提交后位置 |
| GET /v1/orders/{id}/transcript | offset、limit，默认 0 和 64 | 已确认步骤的分页记录 |
| POST /v1/band/compile | BandSpec 分段花带 | 连续 Plan，`segments` 记录各段绝对纬跨度与花数 |
| POST /v1/band/inspect | `spec` 为 BandSpec，`observed` 为 band Plan | 按段分组的校样、格点差异（带 SegmentRef）和浮线 |
| POST /v1/band/orders | BandSpec | 201 新花带工作单和初始位置；后续走 `/v1/orders/{id}/advance` 与 transcript |

应用以 HTTP 400 表示请求 JSON 不符合格式，413 表示超过 4 MiB，422 表示织稿、分段、指令或区间不可用，409 表示过期游标，404 表示工作单不存在，503 表示工作室已满。`/v1/band/*` 三个端点适用同样的请求上限与错误映射，分段规则不满足时返回 422。过期提交和超范围批次均保留已确认位置。单批和单页上限为 64 道。

## 织稿和校样约定

- 经和纬均采用零基绝对坐标，支持负坐标。周期以绝对坐标 0 为相位原点。读取负坐标时回绕到相应循环末尾。窗口支持 1–256 根经和 1–512 道纬。
- `chart.warp` 和 `chart.weft` 各是 1–32 个循环色名，每个非空色名最多 48 字节。矩形 `chart.rows` 最多 32×32，U 表示经在纬上方，D 表示经在纬下方。相同色名也可以有不同交错结构。
- 计划头记录第一道纬前的梭位、经色和窗口，所有经初始处于下位。每步的 `raise` 和 `lower` 为递增的绝对经号。梭子每道从其所在一端到另一端，投梭和打纬构成一道完整操作。
- 校样要求实织计划覆盖相同窗口，并按实际记录用料和起梭。任何格的上下关系或正面颜色不合都会返回该格的目标及实况。一根经在连续多道处于同一面便构成纵向浮线，超过 `float_limit` 才报告。试织批次只结算已闭合浮线，进行中的过长浮线放在工作单状态。全稿结束时结算其余浮线。浮线提示用于复核，可以继续试织。
- 改幅以含端点的绝对经号返回重叠、裁去和新增范围。偶数宽度取中间偏左的经作中心固定点。横幅的共同周期采用各经完整 U/D 组织列和经色的重复周期，`visible` 是当前可见列签名序列在有限窗口中的最小重复间距，可包含末尾残段。完整循环数及余经数按共同周期计算。
- 分段花带（`internal/band`）在一条连续计划内拼接多个分段：抬经状态与梭位跨段携带，段边界步骤只输出相对前一段末梭口的差量。每段用段内局部道号 `k`（从 0 开始）取本端组织格，保证引线长度变化只平移绝对坐标、不改变花段固定开场。校样差异的 `segment`（SegmentRef）给出段序号、段名、角色、`segment_pick` 以及花段的 `flower_index`/`flower_pick`，全部为零基局部坐标；band 校样报告的 `segments[]` 按段分组承载同样的差异列表。
