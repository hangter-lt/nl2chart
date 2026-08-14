/** 澄清问题编号块：品牌蓝圆点编号 + 问题文本 */
export default function ClarifyView({ questions }: { questions?: any[] }) {
  const qs = Array.isArray(questions) ? questions : [];
  return (
    <div className="clarify-card">
      <div className="head">需要澄清</div>
      {qs.length === 0 && <div className="clarify-q"><span className="q-text">请补充更多信息</span></div>}
      {qs.map((q, i) => (
        <div className="clarify-q" key={i}>
          <span className="q-num">{i + 1}</span>
          <span className="q-text">
            {typeof q === 'string' ? q : q?.text ?? q?.question ?? JSON.stringify(q)}
          </span>
        </div>
      ))}
    </div>
  );
}
