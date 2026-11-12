const fs = require('fs');
const path = require('path');
const { root } = require('./infra');

function record(task, status, notes) {
  const roadmap = path.join(root, 'docs/FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md');
  let text = fs.readFileSync(roadmap, 'utf8');
  const pattern = new RegExp('^\\| ' + task + ' \\|.*$', 'm');
  if (!pattern.test(text)) throw new Error('Unknown roadmap task');
  text = text.replace(pattern, line => {
    const columns = line.split('|');
    columns[columns.length - 2] = ' ' + status + ' ';
    return columns.join('|');
  });
  fs.writeFileSync(roadmap, text);
  const log = path.join(root, 'docs/FORWARDING_REVIEW_EXECUTION_LOG.md');
  if (!fs.existsSync(log)) fs.writeFileSync(log, '# 转发改进执行记录\n\n按 [推进路径](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md) 逐项执行。以下验收使用既有 Master/VM1～VM4 环境，不另建服务环境。时间均为 Asia/Shanghai；原始结果见 `docs/benchmarks/2026-10-27/forwarding-review/`。\n\n');
  const timestamp = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai', dateStyle: 'short', timeStyle: 'medium' }).format(new Date());
  fs.appendFileSync(log, `## ${task}：${status}（${timestamp}）\n\n${notes.trim()}\n\n`);
}
module.exports = { record };
