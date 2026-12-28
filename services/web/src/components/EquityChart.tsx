import { useMemo } from "react";
import { fmtNum, fmtTs } from "../format";

interface Props {
  curve: [number, number][];
  height?: number;
}

const W = 800;

// Hand-rolled SVG line chart — no charting dependency.
export function EquityChart({ curve, height = 280 }: Props) {
  const H = height;

  const geom = useMemo(() => {
    if (curve.length < 2) return null;
    const padL = 78;
    const padR = 14;
    const padT = 14;
    const padB = 30;
    let min = Infinity;
    let max = -Infinity;
    for (const [, e] of curve) {
      if (e < min) min = e;
      if (e > max) max = e;
    }
    if (min === max) {
      min -= 1;
      max += 1;
    }
    const innerW = W - padL - padR;
    const innerH = H - padT - padB;
    const x = (i: number) => padL + (i / (curve.length - 1)) * innerW;
    const y = (v: number) => padT + (1 - (v - min) / (max - min)) * innerH;

    const pts = curve.map(([, e], i) => `${x(i).toFixed(1)},${y(e).toFixed(1)}`);
    const line = `M${pts.join(" L")}`;
    const baseY = (H - padB).toFixed(1);
    const area = `${line} L${x(curve.length - 1).toFixed(1)},${baseY} L${x(0).toFixed(1)},${baseY} Z`;
    const mid = (min + max) / 2;

    return {
      line,
      area,
      yMin: y(min),
      yMax: y(max),
      yMid: y(mid),
      yFirst: y(curve[0][1]),
      min,
      max,
      mid,
      startTs: curve[0][0],
      endTs: curve[curve.length - 1][0],
      first: curve[0][1],
      last: curve[curve.length - 1][1],
      padL,
      padR,
      baseY: H - padB,
      axisY: H - 6,
    };
  }, [curve, H]);

  if (!geom) {
    return <div className="chart-empty">Not enough equity points to draw a curve.</div>;
  }

  const up = geom.last >= geom.first;
  const stroke = up ? "var(--up)" : "var(--down)";

  return (
    <svg
      className="equity-chart"
      viewBox={`0 0 ${W} ${H}`}
      role="img"
      aria-label="Equity curve"
    >
      {/* horizontal grid */}
      {[geom.yMax, geom.yMid, geom.yMin].map((yy, i) => (
        <line
          key={i}
          x1={geom.padL}
          x2={W - geom.padR}
          y1={yy}
          y2={yy}
          className="chart-grid"
        />
      ))}
      {/* initial equity baseline */}
      <line
        x1={geom.padL}
        x2={W - geom.padR}
        y1={geom.yFirst}
        y2={geom.yFirst}
        className="chart-baseline"
      />
      <path d={geom.area} fill={stroke} fillOpacity={0.1} />
      <path d={geom.line} fill="none" stroke={stroke} strokeWidth={2} strokeLinejoin="round" />

      {/* y labels */}
      <text x={geom.padL - 8} y={geom.yMax + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.max, 0)}
      </text>
      <text x={geom.padL - 8} y={geom.yMid + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.mid, 0)}
      </text>
      <text x={geom.padL - 8} y={geom.yMin + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.min, 0)}
      </text>
      {/* x labels */}
      <text x={geom.padL} y={geom.axisY} textAnchor="start" className="chart-label">
        {fmtTs(geom.startTs)}
      </text>
      <text x={W - geom.padR} y={geom.axisY} textAnchor="end" className="chart-label">
        {fmtTs(geom.endTs)}
      </text>
    </svg>
  );
}
