import { chip, listFloats, listSteps, miniature } from "./swatch.mjs";
import {
  byId, commandStatus, make, metric, metrics, request, sideText, status, table,
} from "./widgets.mjs";

const kindText = {
  leader: "引线纹",
  flower: "重复花段",
  marker: "收尾标记",
  section: "花段",
};

function colorList(value) {
  return value.split(/[,，]/u).map(item => item.trim()).filter(Boolean);
}

function rowList(value) {
  return value.trim().split(/\r?\n/u).map(item => item.trim()).filter(Boolean);
}

function numberValue(form, name) {
  return form.elements.namedItem(name).valueAsNumber;
}

function textValue(form, name) {
  return form.elements.namedItem(name).value;
}

function segmentChart(form, weftName, rowsName, warp) {
  return { warp, weft: colorList(textValue(form, weftName)), rows: rowList(textValue(form, rowsName)) };
}

// readBand builds the segmented order contract: optional leader once before
// the flower block, the flower repeated the requested number of times, and
// optional finishing mark once after it.
export function readBand() {
  const form = byId("band-form");
  if (!form.reportValidity()) throw new Error("先补齐花段设置。");
  const warp = colorList(textValue(form, "b_warp"));
  const window = {
    left: numberValue(form, "b_left"),
    width: numberValue(form, "b_width"),
    first_pick: numberValue(form, "b_first"),
  };
  const segments = [];
  if (form.elements.namedItem("b_leader_on").checked) {
    segments.push({
      name: textValue(form, "b_leader_name").trim() || "引线纹",
      kind: "leader",
      chart: segmentChart(form, "b_leader_weft", "b_leader_rows", warp),
      picks: numberValue(form, "b_leader_picks"),
    });
  }
  segments.push({
    name: textValue(form, "b_flower_name").trim() || "主花",
    kind: "flower",
    chart: segmentChart(form, "b_flower_weft", "b_flower_rows", warp),
    flowers: numberValue(form, "b_flowers"),
    flower_picks: numberValue(form, "b_flower_picks") || 0,
  });
  if (form.elements.namedItem("b_marker_on").checked) {
    segments.push({
      name: textValue(form, "b_marker_name").trim() || "收尾标记",
      kind: "marker",
      chart: segmentChart(form, "b_marker_weft", "b_marker_rows", warp),
      picks: numberValue(form, "b_marker_picks"),
    });
  }
  return {
    window,
    start_side: textValue(form, "b_side"),
    float_limit: numberValue(form, "b_limit"),
    warp,
    segments,
  };
}

function segmentTable(plan) {
  return table(["段序", "段名", "角色", "绝对纬号", "段内道数", "花数 / 每花道数"],
    plan.segments.map(segment => [
      String(segment.index + 1),
      segment.name,
      kindText[segment.kind] ?? segment.kind,
      segment.first_pick + " 至 " + segment.last_pick,
      String(segment.picks),
      segment.kind === "flower" ? segment.flowers + " 朵 × " + (segment.flower_picks || "组织格") + " 道" : "—",
    ]));
}

// deviationTable renders the proof's segment-located deviations: the segment
// and the pick inside that segment are the first two coordinates.
function deviationTable(differences) {
  if (!differences.length) {
    return make("p", "各段、段内各道纬均与目标花稿一致。");
  }
  return table(
    ["段", "段内纬", "花位", "绝对纬", "经号", "应为色", "实况色", "正面"],
    differences.map(difference => {
      const ref = difference.segment;
      // SegmentRef JSON tags are segment_index/segment/segment_kind/
      // segment_pick/flower_index/flower_pick (all coordinates zero-based).
      const location = ref ? ref.segment_index + 1 + " · " + ref.segment : "—";
      const localPick = ref ? String(ref.segment_pick) : "—";
      const flower = ref && ref.segment_kind === "flower"
        ? "第 " + (ref.flower_index + 1) + " 朵 · 花内第 " + (ref.flower_pick + 1) + " 道"
        : "—";
      return [
        location, localPick, flower, String(difference.pick), String(difference.end),
        chip(difference.expected.color), chip(difference.actual.color),
        difference.expected.raised ? "经在上" : "纬在上",
      ];
    }),
  );
}

function locatedDeviations(differences, title) {
  const details = make("details", null, { class: "report-list" });
  details.append(make("summary", title + " · " + differences.length + " 处"));
  details.append(deviationTable(differences));
  return details;
}

function detailsBlock(title, content) {
  const details = make("details", null, { class: "report-list" });
  details.append(make("summary", title));
  details.append(content);
  return details;
}

function showOrder(next) {
  const label = make("p", next.id + " · 分段花带 · " + (next.complete ? "已织完" : "待续织"),
    { class: "order-name" });
  const figures = metrics(
    metric("已织道数", next.cursor + " / " + next.total),
    metric("当前梭位", sideText(next.position.side)),
    metric("抬起的经", next.position.raised.join("、") || "无"),
  );
  byId("band-order-view").replaceChildren(label, figures,
    listFloats(next.open_floats, "仍在延续的长浮线"));
}

export function bandDesk() {
  const form = byId("band-form");
  const run = form.querySelector("button[type=submit]");
  const openButton = byId("band-order");
  const resetButton = byId("band-reset");
  const work = byId("band-work");
  const advance = byId("band-advance");
  const orderView = byId("band-order-view");
  const rowView = byId("band-row-view");

  let spec = null;
  let order = null;
  let busy = false;

  async function guard(action) {
    if (busy) return;
    busy = true;
    run.disabled = openButton.disabled = advance.disabled = true;
    try {
      await action();
    } catch (error) {
      commandStatus("band", error);
    } finally {
      busy = false;
      run.disabled = false;
      openButton.disabled = false;
      advance.disabled = !order || order.complete;
    }
  }

  form.addEventListener("submit", event => {
    event.preventDefault();
    guard(async () => {
      const nextSpec = readBand();
      const plan = await request("/v1/band/compile", nextSpec);
      const proof = await request("/v1/band/inspect", { spec: nextSpec, observed: plan });
      spec = nextSpec;
      const detail = make("p", "点选织纹查看经纬坐标；偏差按“哪一段、段内哪道纬”列出。",
        { "aria-live": "polite" });
      const board = miniature(proof.rows, spec.window, (end, pick, cell) => {
        detail.textContent = "经 " + end + " / 绝对纬 " + pick + " · " + cell.color +
          " · " + (cell.raised ? "经在上" : "纬在上");
      });
      const totals = metrics(
        metric("总纬数", proof.rows.length),
        metric("分段数", plan.segments.length),
        metric("色面偏差", proof.differences.length),
        metric("超限浮线", proof.floats.length),
      );
      byId("band-view").replaceChildren(
        totals,
        locatedDeviations(proof.differences, "校样偏差定位"),
        detailsBlock("分段接线表 · " + plan.segments.length + " 段", segmentTable(plan)),
        board,
        detail,
        listFloats(proof.floats, "长浮线"),
      );
      status("band", "已校对 " + proof.rows.length + " 道纬、" + plan.segments.length +
        " 段；偏差 " + proof.differences.length + " 处。改引线长度后第一朵花仍从固定纬色开始。");
    });
  });

  resetButton.addEventListener("click", () => {
    form.reset();
    byId("band-view").replaceChildren(make("p", "示例分段花带已恢复，可直接生成花段并校样。"));
    status("band", "已恢复示例：3 道引线 + 2 朵主花 + 2 道收尾标记。");
  });

  openButton.addEventListener("click", () => guard(async () => {
    const nextSpec = readBand();
    const opened = await request("/v1/band/orders", nextSpec);
    spec = nextSpec;
    order = opened;
    showOrder(order);
    rowView.replaceChildren();
    status("band", "已开分段工作单 " + opened.id + "，共 " + opened.total + " 道纬；换段时抬经与梭位连续保留。");
  }));

  work.addEventListener("submit", event => {
    event.preventDefault();
    if (!order || order.complete) return;
    guard(async () => {
      const count = work.elements.namedItem("count").valueAsNumber;
      const batch = await request("/v1/orders/" + order.id + "/advance",
        { cursor: order.cursor, count });
      order = batch.status;
      showOrder(order);
      const detail = make("p", "", { "aria-live": "polite" });
      const board = miniature(batch.proof.rows, spec.window, (end, pick, cell) => {
        detail.textContent = "经 " + end + " / 纬 " + pick + " · " + cell.color +
          " · " + (cell.raised ? "经在上" : "纬在上");
      });
      rowView.replaceChildren(
        make("h3", "本批实织"),
        metrics(metric("本批道数", batch.steps.length), metric("批内偏差", batch.proof.differences.length)),
        board,
        detail,
        locatedDeviations(batch.proof.differences, "本批偏差定位"),
        listSteps(batch.steps),
      );
      status("band", "已确认本批 " + batch.steps.length + " 道；累计 " + order.cursor + " / " + order.total + "。");
    });
  });
}
