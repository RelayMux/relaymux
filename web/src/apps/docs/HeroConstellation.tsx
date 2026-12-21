import { useEffect, useId, useRef } from "react";
import { useStorefrontText, type StorefrontKey } from "@/i18n/storefront";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

const width = 560;
const height = 400;
const center = { x: 280, y: 200 };
const turn = Math.PI * 2;
const rings = [
  { a: 221, b: 117, tilt: -19, period: 45_000 },
  { a: 191, b: 135, tilt: 24, period: 62_000 },
  { a: 154, b: 89, tilt: -56, period: 80_000 },
] as const;
const nodes: ReadonlyArray<{ x: number; y: number; label: StorefrontKey; side: "left" | "right" }> = [
  { x: 111, y: 103, label: "sfNodeText", side: "left" },
  { x: 294, y: 62, label: "sfNodeReasoning", side: "right" },
  { x: 443, y: 107, label: "sfNodeImage", side: "right" },
  { x: 477, y: 235, label: "sfNodeVideo", side: "right" },
  { x: 344, y: 333, label: "sfNodeAudio", side: "right" },
  { x: 156, y: 306, label: "sfNodeEmbeddings", side: "left" },
  { x: 78, y: 209, label: "sfNodeTools", side: "right" },
];
const controls = nodes.map((node) => ({
  x: (node.x + center.x) / 2 + (node.y - center.y) / 3,
  y: (node.y + center.y) / 2 - (node.x - center.x) / 4,
}));

export function HeroConstellation({ brand }: { brand: BrandConfig }) {
  const ts = useStorefrontText();
  const { theme } = useTheme();
  const accent = theme === "dark" ? brand.accentDark : brand.accentLight;
  const id = useId();
  const frame = useRef<HTMLDivElement>(null);
  const layer = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const mark = Array.from(brand.brandName.trim()).slice(0, 2).join("").toUpperCase();

  useEffect(() => {
    const container = frame.current;
    const parallax = layer.current;
    const surface = canvas.current;
    const ctx = surface?.getContext("2d");
    if (!container || !parallax || !surface || !ctx) return;
    const reduced = window.matchMedia("(prefers-reduced-motion: reduce)");
    const attemptLength = 2300;
    let visible = true;
    let pending: number | null = null;
    let last = 0;
    let elapsed = 0;
    let x = 0, y = 0, targetX = 0, targetY = 0;
    const ink = getComputedStyle(container).getPropertyValue("--primary").trim() || accent;

    function paint(context: CanvasRenderingContext2D, time: number) {
      context.clearRect(0, 0, width, height);
      context.fillStyle = ink;
      function dot(px: number, py: number, radius: number, alpha: number) {
        context.globalAlpha = alpha;
        context.beginPath();
        context.arc(px, py, radius, 0, turn);
        context.fill();
      }

      rings.forEach((ring, index) => {
        const tilt = ring.tilt * Math.PI / 180;
        const co = Math.cos(tilt), si = Math.sin(tilt);
        for (let point = 0; point < 7; point += 1) {
          const angle = turn * ((time / ring.period) + point / 7 + index * .22);
          const u = ring.a * Math.cos(angle), v = ring.b * Math.sin(angle);
          dot(center.x + u * co - v * si, center.y + u * si + v * co, point === 0 ? 2.8 : 1.3, point === 0 ? .9 : .28);
        }
      });

      const wave = Math.floor(time / attemptLength);
      const progress = (time % attemptLength) / 1400;
      for (let pulse = 0; pulse < 2; pulse += 1) {
        const index = (wave * 3 + pulse * 2) % nodes.length;
        const node = nodes[index], control = controls[index];
        for (let tail = 0; tail < 7; tail += 1) {
          const travel = progress - tail * .022 - pulse * .23;
          if (travel < 0 || travel >= 1) continue;
          const t = pulse === 0 ? travel : 1 - travel;
          const s = 1 - t;
          const px = s * s * node.x + 2 * s * t * control.x + t * t * center.x;
          const py = s * s * node.y + 2 * s * t * control.y + t * t * center.y;
          dot(px, py, tail === 0 ? 3 : 1.7, Math.sin(Math.PI * travel) * (1 - tail / 7));
        }
      }
      context.globalAlpha = 1;
    }

    function draw(timestamp: number) {
      pending = null;
      if (!ctx || !parallax || document.hidden || reduced.matches || !visible) return;
      const dt = last ? Math.min(timestamp - last, 34) : 0;
      last = timestamp;
      elapsed += dt;
      const smoothing = 1 - Math.exp(-dt / 125);
      x += (targetX - x) * smoothing;
      y += (targetY - y) * smoothing;
      parallax.style.transform = `translate3d(${x.toFixed(2)}px, ${y.toFixed(2)}px, 0)`;
      paint(ctx, elapsed);
      pending = window.requestAnimationFrame(draw);
    }

    function sync() {
      if (!container || !parallax || !ctx) return;
      if (pending !== null) window.cancelAnimationFrame(pending);
      pending = null;
      last = 0;
      if (reduced.matches) {
        container.dataset.motion = "static";
        x = y = targetX = targetY = 0;
        parallax.style.transform = "";
        paint(ctx, 0);
      } else if (!document.hidden && visible) {
        container.dataset.motion = "running";
        pending = window.requestAnimationFrame(draw);
      } else {
        container.dataset.motion = "paused";
      }
    }

    function resize() {
      if (!surface || !container || !ctx) return;
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const { clientWidth, clientHeight } = container;
      surface.width = Math.max(1, Math.round(clientWidth * dpr));
      surface.height = Math.max(1, Math.round(clientHeight * dpr));
      ctx.setTransform(surface.width / width, 0, 0, surface.height / height, 0, 0);
      paint(ctx, reduced.matches ? 0 : elapsed);
    }

    function point(event: PointerEvent) {
      if (!container || event.pointerType !== "mouse" || reduced.matches) return;
      const box = container.getBoundingClientRect();
      targetX = 6 * Math.min(1, Math.max(-1, ((event.clientX - box.left) / box.width) * 2 - 1));
      targetY = 6 * Math.min(1, Math.max(-1, ((event.clientY - box.top) / box.height) * 2 - 1));
    }
    function resetPointer() { targetX = targetY = 0; }

    const size = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(resize);
    const viewport = typeof IntersectionObserver === "undefined" ? null : new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      sync();
    });
    size?.observe(container);
    viewport?.observe(container);
    container.addEventListener("pointermove", point, { passive: true });
    container.addEventListener("pointerleave", resetPointer);
    document.addEventListener("visibilitychange", sync);
    reduced.addEventListener("change", sync);
    resize();
    sync();
    return () => {
      if (pending !== null) window.cancelAnimationFrame(pending);
      size?.disconnect();
      viewport?.disconnect();
      container.removeEventListener("pointermove", point);
      container.removeEventListener("pointerleave", resetPointer);
      document.removeEventListener("visibilitychange", sync);
      reduced.removeEventListener("change", sync);
    };
  }, [accent, theme]);

  return (
    <div ref={frame} data-testid="hero-constellation" aria-hidden="true"
      className="relative mx-auto aspect-[560/400] w-full max-w-[600px] overflow-hidden">
      <div ref={layer} className="absolute inset-0">
        <svg viewBox="0 0 560 400" className="absolute inset-0 size-full">
          <defs>
            <radialGradient id={`${id}-field`}>
              <stop stopColor="var(--primary)" stopOpacity=".16" />
              <stop offset="1" stopColor="var(--primary)" stopOpacity="0" />
            </radialGradient>
            <linearGradient id={`${id}-rim`} x2="1" y2="1">
              <stop stopColor="var(--primary)" stopOpacity=".9" />
              <stop offset=".55" stopColor="var(--border-strong)" />
              <stop offset="1" stopColor="var(--primary)" stopOpacity=".55" />
            </linearGradient>
            <pattern id={`${id}-grid`} width="26" height="26" patternUnits="userSpaceOnUse">
              <circle cx="2" cy="2" r="1" fill="var(--fg-3)" opacity=".20" />
            </pattern>
            <radialGradient id={`${id}-mask-fill`}>
              <stop stopColor="white" />
              <stop offset="1" stopColor="white" stopOpacity="0" />
            </radialGradient>
            <mask id={`${id}-mask`}><rect width={width} height={height} fill={`url(#${id}-mask-fill)`} /></mask>
          </defs>
          <ellipse cx={center.x} cy={center.y} rx="270" ry="193" fill={`url(#${id}-field)`} />
          <rect width={width} height={height} mask={`url(#${id}-mask)`} fill={`url(#${id}-grid)`} />
          {rings.map((ring, index) => (
            <ellipse key={ring.a} cx={center.x} cy={center.y} rx={ring.a} ry={ring.b}
              transform={`rotate(${ring.tilt} ${center.x} ${center.y})`} fill="none"
              stroke="var(--primary)" opacity={.25 - index * .049} strokeDasharray={index === 1 ? "4 6" : undefined} />
          ))}
          {nodes.map((node, index) => (
            <g key={node.label}>
              <path d={`M${node.x} ${node.y} Q${controls[index].x} ${controls[index].y} ${center.x} ${center.y}`}
                fill="none" stroke="var(--primary)" strokeOpacity=".25" />
              <circle cx={node.x} cy={node.y} r="10" fill="var(--primary)" opacity=".13" />
              <circle cx={node.x} cy={node.y} r="3" fill="var(--primary)" />
              <text x={node.x + (node.side === "left" ? -16 : 16)} y={node.y + 4}
                textAnchor={node.side === "left" ? "end" : "start"} fontSize="14" fontWeight="600" fill="var(--fg-2)">
                {ts(node.label)}
              </text>
            </g>
          ))}
        </svg>
        <canvas ref={canvas} className="pointer-events-none absolute inset-0 size-full" />
        <svg viewBox="0 0 560 400" className="pointer-events-none absolute inset-0 size-full">
          <circle cx={center.x} cy={center.y} r="59" fill="var(--primary-soft)" stroke="var(--primary-border)" strokeDasharray="2 5" />
          <path d="M280 153l41 23v48l-41 23-41-23v-48z" fill="var(--card)" stroke={`url(#${id}-rim)`} strokeWidth="2" />
          <path d="M280 160l35 20v40l-35 20-35-20v-40z" fill="var(--primary-soft)" stroke="var(--primary-border)" />
          <text x={center.x} y={center.y} dominantBaseline="central" textAnchor="middle"
            fontSize="26" fontWeight="700" fill="var(--fg)">{mark}</text>
        </svg>
      </div>
    </div>
  );
}
