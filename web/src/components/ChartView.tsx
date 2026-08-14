import { useEffect, useRef } from 'react';
import * as echarts from 'echarts';

interface Props {
  option: any; // ECharts option（由后端 option_gen 生成）
}

/** 图表类型 → 中文标签 */
const TYPE_LABEL: Record<string, string> = {
  bar: '柱状图',
  line: '折线图',
  pie: '饼图',
  scatter: '散点图',
  funnel: '漏斗图',
  radar: '雷达图',
  gauge: '仪表盘',
  heatmap: '热力图',
};

function chartTypeLabel(option: any): string {
  const series = Array.isArray(option?.series) ? option.series : option?.series ? [option.series] : [];
  const type = series[0]?.type ?? '';
  return TYPE_LABEL[type] ?? (type ? type : '图表');
}

/**
 * 基于 ECharts 的图表视图：
 *  - useRef 保存容器 DOM，useEffect 初始化实例并在卸载时 dispose；
 *  - option 变化时 setOption（notMerge 防止残留旧序列）；
 *  - 窗口 resize 时 chart.resize()。
 */
export default function ChartView({ option }: Props) {
  const containerRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<echarts.ECharts | null>(null);

  useEffect(() => {
    if (!containerRef.current) return;
    const chart = echarts.init(containerRef.current);
    chartRef.current = chart;

    const onResize = () => chart.resize();
    window.addEventListener('resize', onResize);

    return () => {
      window.removeEventListener('resize', onResize);
      chart.dispose();
      chartRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (!chartRef.current) return;
    chartRef.current.setOption(option, { notMerge: true });
    // 首次渲染容器可能尚未完成布局，强制 resize 保证尺寸正确
    requestAnimationFrame(() => chartRef.current?.resize());
  }, [option]);

  const title =
    (typeof option?.title === 'object' && option.title.text) ||
    (typeof option?.title === 'string' && option.title) ||
    '数据图表';

  return (
    <div className="result-card">
      <div className="result-card-head">
        <span className="result-card-title">{title}</span>
        <span className="result-card-tag">{chartTypeLabel(option)}</span>
      </div>
      <div className="chart-box" ref={containerRef} style={{ height: 320 }} />
    </div>
  );
}
