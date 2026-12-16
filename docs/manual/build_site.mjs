import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const MANUAL_ROOT = path.resolve("d:\\nyanpass\\docs\\manual");
const SITE_ROOT = path.join(MANUAL_ROOT, "site");
const SHOTS_SRC = path.join(MANUAL_ROOT, "assets", "screenshots");
const SHOTS_DST = path.join(SITE_ROOT, "assets", "screenshots");
const ASSETS_DST = path.join(SITE_ROOT, "assets");

const DOC_PAGES = [
  // Chinese (default /docs/)
  {
    lang: "zh",
    src: "README.md",
    out: "index.html",
    altOut: "en/index.html",
    group: "overview",
    groupLabel: "文档总览",
    shortTitle: "说明书首页与全局架构",
    order: 0,
  },
  {
    lang: "zh",
    src: "user/README.md",
    out: "user/index.html",
    altOut: "en/user/index.html",
    group: "user",
    groupLabel: "普通用户使用手册",
    shortTitle: "用户手册导读与 3 分钟上手",
    order: 1,
  },
  {
    lang: "zh",
    src: "user/01-account-and-overview.md",
    out: "user/01-account-and-overview.html",
    altOut: "en/user/01-account-and-overview.html",
    group: "user",
    groupLabel: "普通用户使用手册",
    shortTitle: "1. 登录注册、概览与个人资料",
    order: 2,
  },
  {
    lang: "zh",
    src: "user/02-forward-rules.md",
    out: "user/02-forward-rules.html",
    altOut: "en/user/02-forward-rules.html",
    group: "user",
    groupLabel: "普通用户使用手册",
    shortTitle: "2. 转发规则全指南",
    order: 3,
  },
  {
    lang: "zh",
    src: "user/03-single-tunnel-and-tools.md",
    out: "user/03-single-tunnel-and-tools.html",
    altOut: "en/user/03-single-tunnel-and-tools.html",
    group: "user",
    groupLabel: "普通用户使用手册",
    shortTitle: "3. 单端隧道、探针与拨测",
    order: 4,
  },
  {
    lang: "zh",
    src: "user/04-shop-orders-affiliate.md",
    out: "user/04-shop-orders-affiliate.html",
    altOut: "en/user/04-shop-orders-affiliate.html",
    group: "user",
    groupLabel: "普通用户使用手册",
    shortTitle: "4. 商城、订单与邀请返佣",
    order: 5,
  },
  {
    lang: "zh",
    src: "admin/README.md",
    out: "admin/index.html",
    altOut: "en/admin/index.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "管理手册导读与建站流程",
    order: 6,
  },
  {
    lang: "zh",
    src: "admin/01-dashboard-users-groups.md",
    out: "admin/01-dashboard-users-groups.html",
    altOut: "en/admin/01-dashboard-users-groups.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "1. 管理概览、用户与用户组",
    order: 7,
  },
  {
    lang: "zh",
    src: "admin/02-device-groups-and-json.md",
    out: "admin/02-device-groups-and-json.html",
    altOut: "en/admin/02-device-groups-and-json.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "2. 设备组管理与高级 JSON",
    order: 8,
  },
  {
    lang: "zh",
    src: "admin/03-node-deployment-and-ops.md",
    out: "admin/03-node-deployment-and-ops.html",
    altOut: "en/admin/03-node-deployment-and-ops.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "3. 节点部署、探针与终端升级",
    order: 9,
  },
  {
    lang: "zh",
    src: "admin/04-commerce-plans-redeem.md",
    out: "admin/04-commerce-plans-redeem.html",
    altOut: "en/admin/04-commerce-plans-redeem.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "4. 套餐、订单、返佣与卡密",
    order: 10,
  },
  {
    lang: "zh",
    src: "admin/05-settings-push-and-linkage.md",
    out: "admin/05-settings-push-and-linkage.html",
    altOut: "en/admin/05-settings-push-and-linkage.html",
    group: "admin",
    groupLabel: "管理员运维手册",
    shortTitle: "5. 系统设置、推送与联动表",
    order: 11,
  },
  // English (/docs/en/)
  {
    lang: "en",
    src: "en/README.md",
    out: "en/index.html",
    altOut: "index.html",
    group: "overview",
    groupLabel: "Documentation Overview",
    shortTitle: "Manual Home & Architecture",
    order: 0,
  },
  {
    lang: "en",
    src: "en/user/README.md",
    out: "en/user/index.html",
    altOut: "user/index.html",
    group: "user",
    groupLabel: "User Manual",
    shortTitle: "User Guide & 3-Min Quickstart",
    order: 1,
  },
  {
    lang: "en",
    src: "en/user/01-account-and-overview.md",
    out: "en/user/01-account-and-overview.html",
    altOut: "user/01-account-and-overview.html",
    group: "user",
    groupLabel: "User Manual",
    shortTitle: "1. Account, Overview & Profile",
    order: 2,
  },
  {
    lang: "en",
    src: "en/user/02-forward-rules.md",
    out: "en/user/02-forward-rules.html",
    altOut: "user/02-forward-rules.html",
    group: "user",
    groupLabel: "User Manual",
    shortTitle: "2. Forwarding Rules Guide",
    order: 3,
  },
  {
    lang: "en",
    src: "en/user/03-single-tunnel-and-tools.md",
    out: "en/user/03-single-tunnel-and-tools.html",
    altOut: "user/03-single-tunnel-and-tools.html",
    group: "user",
    groupLabel: "User Manual",
    shortTitle: "3. Single-End Tunnels & Tools",
    order: 4,
  },
  {
    lang: "en",
    src: "en/user/04-shop-orders-affiliate.md",
    out: "en/user/04-shop-orders-affiliate.html",
    altOut: "user/04-shop-orders-affiliate.html",
    group: "user",
    groupLabel: "User Manual",
    shortTitle: "4. Shop, Orders & Affiliate",
    order: 5,
  },
  {
    lang: "en",
    src: "en/admin/README.md",
    out: "en/admin/index.html",
    altOut: "admin/index.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "Admin Guide & Launch Checklist",
    order: 6,
  },
  {
    lang: "en",
    src: "en/admin/01-dashboard-users-groups.md",
    out: "en/admin/01-dashboard-users-groups.html",
    altOut: "admin/01-dashboard-users-groups.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "1. Dashboard, Users & Groups",
    order: 7,
  },
  {
    lang: "en",
    src: "en/admin/02-device-groups-and-json.md",
    out: "en/admin/02-device-groups-and-json.html",
    altOut: "admin/02-device-groups-and-json.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "2. Device Groups & Advanced JSON",
    order: 8,
  },
  {
    lang: "en",
    src: "en/admin/03-node-deployment-and-ops.md",
    out: "en/admin/03-node-deployment-and-ops.html",
    altOut: "admin/03-node-deployment-and-ops.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "3. Node Deployment & Operations",
    order: 9,
  },
  {
    lang: "en",
    src: "en/admin/04-commerce-plans-redeem.md",
    out: "en/admin/04-commerce-plans-redeem.html",
    altOut: "admin/04-commerce-plans-redeem.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "4. Plans, Orders & Redeem Codes",
    order: 10,
  },
  {
    lang: "en",
    src: "en/admin/05-settings-push-and-linkage.md",
    out: "en/admin/05-settings-push-and-linkage.html",
    altOut: "admin/05-settings-push-and-linkage.html",
    group: "admin",
    groupLabel: "Admin Manual",
    shortTitle: "5. Settings, Push & Linkage Matrix",
    order: 11,
  },
];

const SRC_TO_OUT = new Map(
  DOC_PAGES.map((p) => [path.resolve(MANUAL_ROOT, p.src), p.out])
);

function escapeHtml(s) {
  return String(s)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function slugify(text) {
  return text
    .trim()
    .toLowerCase()
    .replace(/[`*_~]/g, "")
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .replace(/\s+/g, "-");
}

function stripMdForSearch(text) {
  return text
    .replace(/```mermaid[\s\S]*?```/g, " ")
    .replace(/```[^\n]*\n([\s\S]*?)```/g, "$1")
    .replace(/!\[[^\]]*\]\([^)]+\)/g, " ")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/[`*#>|]/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function relHref(fromOut, toOut) {
  const fromDir = path.posix.dirname(fromOut);
  let r = path.posix.relative(fromDir, toOut);
  if (!r) r = path.posix.basename(toOut);
  return r;
}

function rewriteLink(rawHref, srcFilePath, currentOut) {
  const trimmed = rawHref.trim();
  if (/^(https?:|mailto:)/i.test(trimmed)) {
    return { href: trimmed, external: true };
  }
  if (trimmed.startsWith("#")) {
    return { href: trimmed, external: false };
  }
  const [relPath, hash] = trimmed.split("#");
  const absTarget = path.resolve(path.dirname(srcFilePath), relPath);
  const mappedOut = SRC_TO_OUT.get(absTarget);
  if (mappedOut) {
    const href = relHref(currentOut, mappedOut) + (hash ? `#${hash}` : "");
    return { href, external: false };
  }
  // Check screenshots
  const relFromShots = path.relative(SHOTS_SRC, absTarget);
  if (!relFromShots.startsWith("..") && !path.isAbsolute(relFromShots)) {
    const dstOut = path.posix.join(
      "assets",
      "screenshots",
      relFromShots.split(path.sep).join("/")
    );
    return { href: relHref(currentOut, dstOut), external: false };
  }
  return { href: trimmed, external: false };
}

function renderInline(text, srcFilePath, currentOut) {
  const tokens = [];
  const hold = (html) => {
    const idx = tokens.length;
    tokens.push(html);
    return `\u0000TOK${idx}\u0000`;
  };

  let s = String(text);

  // Protect inline code spans first
  s = s.replace(/`([^`]+?)`/g, (_, code) => {
    return hold(`<code>${escapeHtml(code)}</code>`);
  });

  // Images ![alt](url)
  s = s.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, (_, alt, url) => {
    const { href } = rewriteLink(url, srcFilePath, currentOut);
    return hold(
      `<figure class="doc-figure"><img src="${escapeHtml(
        href
      )}" alt="${escapeHtml(alt)}" decoding="async" data-zoomable="1" /><figcaption>${escapeHtml(
        alt
      )}</figcaption></figure>`
    );
  });

  // Links [text](url)
  s = s.replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, label, url) => {
    const { href, external } = rewriteLink(url, srcFilePath, currentOut);
    const attrs = external
      ? ` href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer"`
      : ` href="${escapeHtml(href)}"`;
    const renderedLabel = renderInlineSimple(label, tokens);
    return hold(`<a${attrs}>${renderedLabel}</a>`);
  });

  // Allow <br/> and <br> from markdown tables
  s = s.replace(/<br\s*\/?>/gi, () => hold("<br />"));

  s = escapeHtml(s);

  // Bold **text**
  s = s.replace(/\*\*([^*]+?)\*\*/g, "<strong>$1</strong>");
  // Italic *text* (avoid matching stray * in math/filenames)
  s = s.replace(/(^|[^\w\\])\*([^*\n]+?)\*(?!\w)/g, "$1<em>$2</em>");

  // Restore tokens
  s = s.replace(/\u0000TOK(\d+)\u0000/g, (_, idx) => tokens[Number(idx)]);
  return s;
}

function renderInlineSimple(text, tokens) {
  let s = String(text);
  s = escapeHtml(s);
  s = s.replace(/\*\*([^*]+?)\*\*/g, "<strong>$1</strong>");
  s = s.replace(/\u0000TOK(\d+)\u0000/g, (_, idx) => tokens[Number(idx)]);
  return s;
}

function splitTableRow(line) {
  let trimmed = line.trim();
  if (trimmed.startsWith("|")) trimmed = trimmed.slice(1);
  if (trimmed.endsWith("|")) trimmed = trimmed.slice(0, -1);
  const cells = [];
  let cur = "";
  let inCode = false;
  for (let i = 0; i < trimmed.length; i++) {
    const ch = trimmed[i];
    if (ch === "`") {
      inCode = !inCode;
      cur += ch;
    } else if (ch === "\\" && trimmed[i + 1] === "|") {
      cur += "|";
      i++;
    } else if (ch === "|" && !inCode) {
      cells.push(cur.trim());
      cur = "";
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());
  return cells;
}

function isTableSeparator(line) {
  const cells = splitTableRow(line);
  return (
    cells.length >= 1 &&
    cells.every((c) => /^:?-{2,}:?$/.test(c.trim()))
  );
}

function renderMathBlock(latex, lang = "zh") {
  // Exact formula present in admin/04-commerce-plans-redeem.md
  if (latex.includes("用户本次扣除额度")) {
    return `<div class="formula-card" role="math" aria-label="用户本次扣除额度计算公式">
      <div class="formula-title">计费精度公式</div>
      <div class="formula-expr">用户本次扣除额度 = ⌊ 节点上报原始字节 × (入口倍率 + 出口倍率) + 历史余数 ⌋</div>
    </div>`;
  }
  if (latex.includes("User Billed Bytes")) {
    return `<div class="formula-card" role="math" aria-label="User billed traffic calculation formula">
      <div class="formula-title">Billing Precision Formula</div>
      <div class="formula-expr">User Billed Bytes = ⌊ Raw Node Reported Bytes × (Inbound Ratio + Outbound Ratio) + Previous Remainder ⌋</div>
    </div>`;
  }
  return `<div class="formula-card"><div class="formula-expr">${escapeHtml(
    latex
  )}</div></div>`;
}

function parseMarkdown(mdText, srcFilePath, currentOut, mermaidSvgs, lang = "zh") {
  const isEn = lang === "en";
  const lines = mdText.replace(/\r\n/g, "\n").split("\n");
  const toc = [];
  const headingCounts = {};
  let pageTitle = "";
  let i = 0;

  function parseBlocks(minIndent = 0) {
    const parts = [];
    while (i < lines.length) {
      const line = lines[i];
      if (!line.trim()) {
        i++;
        continue;
      }

      const indent = line.match(/^ */)[0].length;
      if (minIndent > 0 && indent < minIndent) {
        break;
      }

      const trimmed = line.trim();

      // Fenced code block
      const fenceMatch = /^```([^\s`]*)\s*$/.exec(trimmed);
      if (fenceMatch) {
        const lang = fenceMatch[1] || "";
        i++;
        const codeLines = [];
        while (i < lines.length && !/^```\s*$/.test(lines[i].trim())) {
          codeLines.push(lines[i]);
          i++;
        }
        if (i < lines.length) i++;
        const code = codeLines.join("\n");
        if (lang.toLowerCase() === "mermaid") {
          const svg = mermaidSvgs.get(code.trim());
          if (svg) {
            parts.push(
              `<div class="mermaid-card">${svg}<details class="mermaid-src"><summary>${
                isEn ? "View Diagram Source (Mermaid)" : "查看架构图源码 (Mermaid)"
              }</summary><pre><code>${escapeHtml(
                code
              )}</code></pre></details></div>`
            );
          } else {
            parts.push(
              `<div class="mermaid-card"><pre class="mermaid">${escapeHtml(
                code
              )}</pre></div>`
            );
          }
        } else {
          const langLabel = lang ? lang.toUpperCase() : "TEXT";
          parts.push(
            `<div class="code-block"><div class="code-head"><span class="code-lang">${escapeHtml(
              langLabel
            )}</span><button type="button" class="copy-btn" data-copy>${
              isEn ? "Copy" : "复制"
            }</button></div><pre><code>${escapeHtml(
              code
            )}</code></pre></div>`
          );
        }
        continue;
      }

      // Display math $$...$$
      if (trimmed.startsWith("$$") && trimmed.endsWith("$$") && trimmed.length > 4) {
        const expr = trimmed.slice(2, -2).trim();
        i++;
        parts.push(renderMathBlock(expr, lang));
        continue;
      }

      // Horizontal rule
      if (/^---+$/.test(trimmed)) {
        i++;
        parts.push("<hr />");
        continue;
      }

      // Heading
      const hMatch = /^(#{1,6})\s+(.+?)\s*$/.exec(trimmed);
      if (hMatch && minIndent === 0) {
        const level = hMatch[1].length;
        const rawText = hMatch[2].trim();
        let id = slugify(rawText);
        if (headingCounts[id] !== undefined) {
          headingCounts[id]++;
          id = `${id}-${headingCounts[id]}`;
        } else {
          headingCounts[id] = 0;
        }
        if (level === 1 && !pageTitle) {
          pageTitle = rawText.replace(/[`*_]/g, "");
        }
        if (level === 2 || level === 3) {
          toc.push({
            level,
            id,
            text: rawText.replace(/[`*_]/g, "").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1"),
          });
        }
        i++;
        const inner = renderInline(rawText, srcFilePath, currentOut);
        parts.push(
          `<h${level} id="${escapeHtml(id)}">${inner}<a class="anchor-link" href="#${escapeHtml(
            id
          )}" aria-label="${isEn ? "Section link" : "本节链接"}">#</a></h${level}>`
        );
        continue;
      }

      // Blockquote
      if (trimmed.startsWith(">")) {
        const quoteLines = [];
        while (i < lines.length && lines[i].trim().startsWith(">")) {
          quoteLines.push(lines[i].trim().replace(/^>\s?/, ""));
          i++;
        }
        const quoteHtml = quoteLines
          .map((ql) =>
            ql.trim()
              ? `<p>${renderInline(ql, srcFilePath, currentOut)}</p>`
              : ""
          )
          .join("");
        const isWarn = /注意|警告|拦截|禁止|不可覆盖|慎重|caution|warning|important|blocked|denied|prohibited|before purchasing/i.test(
          quoteLines.join(" ")
        );
        parts.push(
          `<blockquote class="${
            isWarn ? "callout callout-warn" : "callout callout-info"
          }">${quoteHtml}</blockquote>`
        );
        continue;
      }

      // Table
      if (
        trimmed.includes("|") &&
        i + 1 < lines.length &&
        isTableSeparator(lines[i + 1])
      ) {
        const headers = splitTableRow(trimmed);
        const aligns = splitTableRow(lines[i + 1]).map((c) => {
          const t = c.trim();
          if (t.startsWith(":") && t.endsWith(":")) return "center";
          if (t.endsWith(":")) return "right";
          return "left";
        });
        i += 2;
        const rows = [];
        while (i < lines.length) {
          const rowLine = lines[i];
          if (!rowLine.trim() || !rowLine.includes("|")) break;
          rows.push(splitTableRow(rowLine));
          i++;
        }
        const thead = headers
          .map(
            (h, idx) =>
              `<th style="text-align:${aligns[idx] || "left"}">${renderInline(
                h,
                srcFilePath,
                currentOut
              )}</th>`
          )
          .join("");
        const tbody = rows
          .map(
            (r) =>
              `<tr>${headers
                .map(
                  (_, idx) =>
                    `<td style="text-align:${
                      aligns[idx] || "left"
                    }">${renderInline(r[idx] ?? "", srcFilePath, currentOut)}</td>`
                )
                .join("")}</tr>`
          )
          .join("");
        parts.push(
          `<div class="table-wrap"><table><thead><tr>${thead}</tr></thead><tbody>${tbody}</tbody></table></div>`
        );
        continue;
      }

      // Unordered or Ordered list
      const listMatch = /^(\s*)([-*]|\d+\.)\s+(.+)$/.exec(line);
      if (listMatch) {
        const baseIndent = listMatch[1].length;
        const ordered = /\d+\./.test(listMatch[2]);
        const tag = ordered ? "ol" : "ul";
        const items = [];

        while (i < lines.length) {
          const curLine = lines[i];
          if (!curLine.trim()) {
            // Look ahead to see if list continues at same or deeper indent
            let j = i + 1;
            while (j < lines.length && !lines[j].trim()) j++;
            if (
              j < lines.length &&
              /^(\s*)([-*]|\d+\.)\s+/.test(lines[j]) &&
              lines[j].match(/^ */)[0].length === baseIndent
            ) {
              i = j;
              continue;
            }
            break;
          }
          const curMatch = /^(\s*)([-*]|\d+\.)\s+(.+)$/.exec(curLine);
          if (!curMatch) break;
          const curIndent = curMatch[1].length;
          const curOrdered = /\d+\./.test(curMatch[2]);
          if (curIndent !== baseIndent || curOrdered !== ordered) break;

          const firstText = curMatch[3];
          i++;
          // Collect continuation lines / nested blocks belonging to this item
          const subHtml = [];
          subHtml.push(renderInline(firstText, srcFilePath, currentOut));

          while (i < lines.length) {
            const nxt = lines[i];
            if (!nxt.trim()) {
              let j = i + 1;
              while (j < lines.length && !lines[j].trim()) j++;
              if (
                j < lines.length &&
                lines[j].match(/^ */)[0].length > baseIndent
              ) {
                i = j;
                continue;
              }
              break;
            }
            const nxtIndent = nxt.match(/^ */)[0].length;
            if (nxtIndent <= baseIndent) break;

            // Nested list, code block, formula, or continuation paragraph
            const subTrim = nxt.trim();
            if (
              /^([-*]|\d+\.)\s+/.test(subTrim) ||
              subTrim.startsWith("```") ||
              (subTrim.startsWith("$$") && subTrim.endsWith("$$"))
            ) {
              subHtml.push(parseBlocks(nxtIndent));
            } else {
              subHtml.push(
                `<div class="li-cont">${renderInline(
                  subTrim,
                  srcFilePath,
                  currentOut
                )}</div>`
              );
              i++;
            }
          }

          items.push(`<li>${subHtml.join("")}</li>`);
        }

        parts.push(`<${tag}>${items.join("")}</${tag}>`);
        continue;
      }

      // Standalone image line ![alt](path)
      const imgOnly = /^!\[([^\]]*)\]\(([^)]+)\)\s*$/.exec(trimmed);
      if (imgOnly) {
        i++;
        parts.push(renderInline(trimmed, srcFilePath, currentOut));
        continue;
      }

      // Paragraph
      const paraLines = [];
      while (i < lines.length) {
        const l = lines[i];
        const t = l.trim();
        if (
          !t ||
          /^```/.test(t) ||
          /^---+$/.test(t) ||
          /^#{1,6}\s+/.test(t) ||
          t.startsWith(">") ||
          /^([-*]|\d+\.)\s+/.test(t) ||
          (t.startsWith("$$") && t.endsWith("$$")) ||
          /^!\[[^\]]*\]\([^)]+\)\s*$/.test(t) ||
          (t.includes("|") &&
            i + 1 < lines.length &&
            isTableSeparator(lines[i + 1]))
        ) {
          break;
        }
        paraLines.push(t);
        i++;
      }
      if (paraLines.length > 0) {
        parts.push(
          `<p>${renderInline(
            paraLines.join(" "),
            srcFilePath,
            currentOut
          )}</p>`
        );
      } else {
        i++;
      }
    }
    return parts.join("\n");
  }

  const htmlBody = parseBlocks(0);
  return { htmlBody, toc, title: pageTitle };
}

async function preRenderMermaid(diagrams) {
  const result = new Map();
  if (diagrams.length === 0) return result;
  let puppeteer;
  try {
    puppeteer = require("d:\\nyanpass\\frontend\\node_modules\\puppeteer-core");
  } catch {
    console.log("puppeteer-core not found; skipping Mermaid pre-render.");
    return result;
  }

  const chromePath = fs.existsSync(
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
  )
    ? "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
    : "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";

  let browser;
  try {
    browser = await puppeteer.launch({
      executablePath: chromePath,
      headless: true,
      args: ["--no-sandbox", "--disable-setuid-sandbox"],
    });
    const page = await browser.newPage();
    await page.setViewport({ width: 1280, height: 800, deviceScaleFactor: 2 });
    const html = `<!doctype html><html><head><meta charset="utf-8" />
    <script src="https://cdn.jsdelivr.net/npm/mermaid@11/dist/mermaid.min.js"></script>
    </head><body style="background:#0f172a;color:#e2e8f0;font-family:system-ui,-apple-system,'Segoe UI','PingFang SC','Microsoft YaHei',sans-serif;">
    <div id="stage"></div>
    <script>
      window.renderAll = async (items) => {
        if (!window.mermaid) return { error: 'no mermaid' };
        window.mermaid.initialize({
          startOnLoad: false,
          theme: 'dark',
          themeVariables: {
            background: 'transparent',
            primaryColor: '#1e3a8a',
            primaryTextColor: '#f8fafc',
            primaryBorderColor: '#60a5fa',
            lineColor: '#94a3b8',
            secondaryColor: '#1e293b',
            tertiaryColor: '#0f172a',
            fontFamily: "system-ui,-apple-system,'PingFang SC','Microsoft YaHei',sans-serif"
          }
        });
        const out = {};
        for (let idx = 0; idx < items.length; idx++) {
          const { svg } = await window.mermaid.render('mmd-' + idx, items[idx]);
          out[idx] = svg;
        }
        return out;
      };
    </script></body></html>`;
    await page.setContent(html, { waitUntil: "networkidle0", timeout: 15000 });
    const rendered = await page.evaluate(
      (items) => window.renderAll(items),
      diagrams
    );
    if (rendered && !rendered.error) {
      diagrams.forEach((src, idx) => {
        if (rendered[idx]) result.set(src, rendered[idx]);
      });
      console.log(`Pre-rendered ${result.size}/${diagrams.length} Mermaid SVGs.`);
    } else {
      console.log("Mermaid CDN unavailable during build; using fallback.");
    }
  } catch (err) {
    console.log("Mermaid pre-render skipped:", err.message);
  } finally {
    if (browser) await browser.close();
  }
  return result;
}

function buildSidebar(currentOut, lang = "zh") {
  const isEn = lang === "en";
  const groups = isEn
    ? [
        { key: "overview", label: "Overview", badge: "INDEX" },
        { key: "user", label: "User Manual", badge: "USER" },
        { key: "admin", label: "Admin Manual", badge: "ADMIN" },
      ]
    : [
        { key: "overview", label: "总览", badge: "INDEX" },
        { key: "user", label: "普通用户使用手册", badge: "USER" },
        { key: "admin", label: "管理员运维手册", badge: "ADMIN" },
      ];
  return groups
    .map((g) => {
      const items = DOC_PAGES.filter((p) => p.lang === lang && p.group === g.key)
        .map((p) => {
          const active = p.out === currentOut ? " active" : "";
          const href = relHref(currentOut, p.out);
          return `<li><a class="nav-link${active}" href="${escapeHtml(
            href
          )}">${escapeHtml(p.shortTitle)}</a></li>`;
        })
        .join("");
      return `<div class="nav-group" data-group="${g.key}">
        <div class="nav-group-title"><span>${escapeHtml(
          g.label
        )}</span><span class="nav-badge nav-badge-${g.key}">${
        g.badge
      }</span></div>
        <ul>${items}</ul>
      </div>`;
    })
    .join("\n");
}

function buildPageHtml(page, parsed, langPages, langIdx) {
  const isEn = page.lang === "en";
  const styleHref = relHref(page.out, "assets/style.css");
  const searchDataHref = relHref(
    page.out,
    isEn ? "assets/search-data-en.js" : "assets/search-data.js"
  );
  const appJsHref = relHref(page.out, "assets/app.js");
  const homeHref = relHref(page.out, isEn ? "en/index.html" : "index.html");
  const altHref = relHref(page.out, page.altOut);
  const prev = langIdx > 0 ? langPages[langIdx - 1] : null;
  const next = langIdx < langPages.length - 1 ? langPages[langIdx + 1] : null;

  const ui = isEn
    ? {
        htmlLang: "en",
        siteTitleSuffix: "HyperRelay Help Center",
        menuAria: "Toggle navigation",
        brandSub: "Online Documentation",
        searchTrigger: "Search features, fields, CLI flags or troubleshooting…",
        roleAria: "Filter by role",
        roleAll: "All",
        roleUser: "User Manual",
        roleAdmin: "Admin Manual",
        langSwitchLabel: "中文",
        langSwitchTitle: "切换到中文手册",
        themeTitle: "Toggle light/dark theme",
        breadcrumbHome: "HyperRelay Docs",
        pagerAria: "Chapter navigation",
        pagerPrev: "← Previous",
        pagerNext: "Next →",
        footerLeft: "HyperRelay Official User & Ops Documentation · Source-Verified",
        footerRight: "Press <kbd>Ctrl K</kbd> to search docs anytime",
        tocTitle: "On This Page",
        searchDialogAria: "Search documentation",
        searchPlaceholder: "Search keywords, e.g. fallback_group, --allow-targets, ratio, Telegram…",
        searchEmpty: "Type 1 or more keywords to search across all User Manual and Admin Manual chapters.",
        lightboxCloseAria: "Close image preview",
      }
    : {
        htmlLang: "zh-CN",
        siteTitleSuffix: "HyperRelay 帮助中心",
        menuAria: "展开导航",
        brandSub: "在线帮助文档",
        searchTrigger: "搜索功能、字段名、CLI 参数或排障关键词…",
        roleAria: "角色筛选",
        roleAll: "全部",
        roleUser: "用户手册",
        roleAdmin: "管理员手册",
        langSwitchLabel: "EN",
        langSwitchTitle: "Switch to English Manual",
        themeTitle: "切换深浅色主题",
        breadcrumbHome: "HyperRelay 文档中心",
        pagerAria: "章节翻页",
        pagerPrev: "← 上一篇",
        pagerNext: "下一篇 →",
        footerLeft: "HyperRelay 官方使用与运维文档 · 源码级核对版本",
        footerRight: "按 <kbd>Ctrl K</kbd> 随时检索全站内容",
        tocTitle: "本页目录",
        searchDialogAria: "全站搜索",
        searchPlaceholder: "输入关键字，如 备用设备组、--allow-targets、计费倍率、TG 推送…",
        searchEmpty: "输入 1 个以上关键词开始全文检索（支持用户手册与管理员手册所有章节及字段）。",
        lightboxCloseAria: "关闭大图",
      };

  const tocItems = parsed.toc
    .map(
      (t) =>
        `<li class="toc-l${t.level}"><a href="#${escapeHtml(
          t.id
        )}">${escapeHtml(t.text)}</a></li>`
    )
    .join("");

  const pagerHtml = `<nav class="doc-pager" aria-label="${escapeHtml(ui.pagerAria)}">
    ${
      prev
        ? `<a class="pager-card pager-prev" href="${escapeHtml(
            relHref(page.out, prev.out)
          )}"><span class="pager-dir">${escapeHtml(ui.pagerPrev)}</span><strong>${escapeHtml(
            prev.shortTitle
          )}</strong><small>${escapeHtml(prev.groupLabel)}</small></a>`
        : `<span class="pager-spacer"></span>`
    }
    ${
      next
        ? `<a class="pager-card pager-next" href="${escapeHtml(
            relHref(page.out, next.out)
          )}"><span class="pager-dir">${escapeHtml(ui.pagerNext)}</span><strong>${escapeHtml(
            next.shortTitle
          )}</strong><small>${escapeHtml(next.groupLabel)}</small></a>`
        : `<span class="pager-spacer"></span>`
    }
  </nav>`;

  return `<!doctype html>
<html lang="${ui.htmlLang}" data-theme="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>${escapeHtml(parsed.title || page.shortTitle)} - ${escapeHtml(ui.siteTitleSuffix)}</title>
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Cdefs%3E%3ClinearGradient id='g' x1='0' y1='0' x2='1' y2='1'%3E%3Cstop offset='0%25' stop-color='%231677ff'/%3E%3Cstop offset='100%25' stop-color='%230965dc'/%3E%3C/linearGradient%3E%3C/defs%3E%3Crect width='32' height='32' rx='8' fill='url(%23g)'/%3E%3Cg transform='translate(4,4)' fill='none' stroke='%23ffffff' stroke-width='2.1' stroke-linecap='round' stroke-linejoin='round'%3E%3Ccircle cx='12' cy='4.5' r='2.5'/%3E%3Cpath d='m10.2 6.3-3.9 3.9'/%3E%3Ccircle cx='4.5' cy='12' r='2.5'/%3E%3Cpath d='M7 12h10'/%3E%3Ccircle cx='19.5' cy='12' r='2.5'/%3E%3Cpath d='m13.8 17.7 3.9-3.9'/%3E%3Ccircle cx='12' cy='19.5' r='2.5'/%3E%3C/g%3E%3C/svg%3E" />
  <link rel="icon" sizes="any" href="/favicon.ico" />
  <link rel="stylesheet" href="${escapeHtml(styleHref)}" />
  <script>
    (function () {
      try {
        var saved = localStorage.getItem("hyperrelay.manual.theme");
        if (saved === "light" || saved === "dark") {
          document.documentElement.setAttribute("data-theme", saved);
        }
      } catch (e) {}
    })();
  </script>
</head>
<body data-page-out="${escapeHtml(page.out)}" data-root-prefix="${escapeHtml(
    relHref(page.out, "index.html").replace(/index\.html$/, "")
  )}">
  <header class="topbar">
    <div class="topbar-left">
      <button type="button" class="menu-toggle" id="menuToggle" aria-label="${escapeHtml(ui.menuAria)}">☰</button>
      <a class="brand" href="${escapeHtml(homeHref)}">
        <span class="brand-logo" aria-hidden="true">⇄</span>
        <span class="brand-name">HyperRelay</span>
        <span class="brand-sub">${escapeHtml(ui.brandSub)}</span>
      </a>
    </div>
    <div class="topbar-center">
      <button type="button" class="search-trigger" id="searchTrigger">
        <span class="search-icon">🔍</span>
        <span>${escapeHtml(ui.searchTrigger)}</span>
        <kbd>Ctrl K</kbd>
      </button>
    </div>
    <div class="topbar-right">
      <div class="role-tabs" role="tablist" aria-label="${escapeHtml(ui.roleAria)}">
        <button type="button" class="role-tab is-active" data-role="all">${escapeHtml(ui.roleAll)}</button>
        <button type="button" class="role-tab" data-role="user">${escapeHtml(ui.roleUser)}</button>
        <button type="button" class="role-tab" data-role="admin">${escapeHtml(ui.roleAdmin)}</button>
      </div>
      <a class="lang-switch" href="${escapeHtml(altHref)}" title="${escapeHtml(ui.langSwitchTitle)}">${escapeHtml(ui.langSwitchLabel)}</a>
      <button type="button" class="theme-toggle" id="themeToggle" title="${escapeHtml(ui.themeTitle)}">☀ / 🌙</button>
    </div>
  </header>

  <div class="layout">
    <aside class="sidebar" id="sidebar">
      <div class="sidebar-inner">
        ${buildSidebar(page.out, page.lang)}
      </div>
    </aside>

    <main class="main">
      <div class="breadcrumbs">
        <a href="${escapeHtml(homeHref)}">${escapeHtml(ui.breadcrumbHome)}</a>
        <span>/</span>
        <span>${escapeHtml(page.groupLabel)}</span>
        <span>/</span>
        <strong>${escapeHtml(page.shortTitle)}</strong>
      </div>
      <article class="doc-article">
        ${parsed.htmlBody}
      </article>
      ${pagerHtml}
      <footer class="doc-footer">
        <span>${escapeHtml(ui.footerLeft)}</span>
        <span>${ui.footerRight}</span>
      </footer>
    </main>

    <aside class="toc" aria-label="${escapeHtml(ui.tocTitle)}">
      <div class="toc-inner">
        <div class="toc-title">${escapeHtml(ui.tocTitle)}</div>
        <ul>${tocItems}</ul>
      </div>
    </aside>
  </div>

  <div class="search-modal" id="searchModal" hidden>
    <div class="search-backdrop" data-close-search></div>
    <div class="search-dialog" role="dialog" aria-modal="true" aria-label="${escapeHtml(ui.searchDialogAria)}">
      <div class="search-input-wrap">
        <span>🔍</span>
        <input type="search" id="searchInput" placeholder="${escapeHtml(ui.searchPlaceholder)}" autocomplete="off" />
        <button type="button" class="search-close" data-close-search>Esc</button>
      </div>
      <div class="search-results" id="searchResults">
        <div class="search-empty">${escapeHtml(ui.searchEmpty)}</div>
      </div>
    </div>
  </div>

  <div class="lightbox" id="lightbox" hidden>
    <div class="lightbox-backdrop" data-close-lightbox></div>
    <figure class="lightbox-frame">
      <img id="lightboxImg" src="" alt="" />
      <figcaption id="lightboxCaption"></figcaption>
      <button type="button" class="lightbox-close" data-close-lightbox aria-label="${escapeHtml(ui.lightboxCloseAria)}">✕</button>
    </figure>
  </div>

  <script src="${escapeHtml(searchDataHref)}"></script>
  <script src="${escapeHtml(appJsHref)}"></script>
</body>
</html>`;
}

const STYLE_CSS = `:root {
  --bg: #0b111e;
  --bg-elevated: #111827;
  --bg-card: #151f32;
  --bg-code: #090e18;
  --border: #223049;
  --text: #e2e8f0;
  --text-muted: #94a3b8;
  --heading: #f8fafc;
  --accent: #3b82f6;
  --accent-soft: rgba(59, 130, 246, 0.14);
  --green: #10b981;
  --amber: #f59e0b;
  --shadow: 0 12px 32px rgba(0, 0, 0, 0.4);
  --topbar-h: 60px;
}

html[data-theme="light"] {
  --bg: #f8fafc;
  --bg-elevated: #ffffff;
  --bg-card: #f1f5f9;
  --bg-code: #0f172a;
  --border: #e2e8f0;
  --text: #1e293b;
  --text-muted: #64748b;
  --heading: #0f172a;
  --accent: #2563eb;
  --accent-soft: rgba(37, 99, 235, 0.1);
  --shadow: 0 10px 28px rgba(15, 23, 42, 0.08);
}

* { box-sizing: border-box; }
html { scroll-behavior: smooth; scroll-padding-top: calc(var(--topbar-h) + 20px); }
body {
  margin: 0;
  background: var(--bg);
  color: var(--text);
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
  line-height: 1.72;
  font-size: 15px;
}

.topbar {
  position: sticky;
  top: 0;
  z-index: 40;
  height: var(--topbar-h);
  background: color-mix(in srgb, var(--bg-elevated) 92%, transparent);
  backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--border);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 0 20px;
}

.topbar-left, .topbar-right { display: flex; align-items: center; gap: 10px; }
.topbar-center { flex: 1; max-width: 460px; }

.menu-toggle {
  display: none;
  background: var(--bg-card);
  color: var(--text);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 6px 10px;
  cursor: pointer;
}

.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  text-decoration: none;
  color: var(--heading);
  font-weight: 700;
}
.brand-logo {
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: linear-gradient(135deg, #2563eb, #3b82f6);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 16px;
}
.brand-sub {
  font-size: 12px;
  font-weight: 500;
  color: var(--text-muted);
  padding: 2px 7px;
  border-radius: 999px;
  border: 1px solid var(--border);
}

.search-trigger {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--bg-card);
  border: 1px solid var(--border);
  color: var(--text-muted);
  border-radius: 10px;
  padding: 7px 12px;
  font-size: 13px;
  cursor: pointer;
  transition: border-color .15s;
}
.search-trigger:hover { border-color: var(--accent); color: var(--text); }
.search-trigger kbd {
  margin-left: auto;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: 5px;
  padding: 1px 6px;
  font-size: 11px;
  color: var(--text-muted);
}

.role-tabs {
  display: flex;
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 9px;
  padding: 2px;
}
.role-tab {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 12.5px;
  padding: 5px 10px;
  border-radius: 7px;
  cursor: pointer;
}
.role-tab.is-active {
  background: var(--accent);
  color: #fff;
  font-weight: 600;
}

.lang-switch,
.theme-toggle {
  background: var(--bg-card);
  border: 1px solid var(--border);
  color: var(--text);
  border-radius: 9px;
  padding: 6px 10px;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  text-decoration: none;
  display: inline-flex;
  align-items: center;
  line-height: 1.2;
  transition: border-color .15s, color .15s;
}
.lang-switch:hover,
.theme-toggle:hover {
  border-color: var(--accent);
  color: var(--heading);
}

.layout {
  max-width: 1520px;
  margin: 0 auto;
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr) 230px;
  gap: 24px;
  padding: 0 20px;
}

.sidebar {
  position: sticky;
  top: var(--topbar-h);
  height: calc(100vh - var(--topbar-h));
  overflow-y: auto;
  border-right: 1px solid var(--border);
  padding: 20px 14px 40px 0;
}

.nav-group { margin-bottom: 22px; }
.nav-group.is-hidden { display: none; }
.nav-group-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: .04em;
  color: var(--text-muted);
  margin-bottom: 8px;
  padding: 0 8px;
}
.nav-badge {
  font-size: 10px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-card);
  border: 1px solid var(--border);
}
.nav-badge-user { color: #34d399; }
.nav-badge-admin { color: #60a5fa; }

.nav-group ul { list-style: none; margin: 0; padding: 0; }
.nav-link {
  display: block;
  padding: 7px 10px;
  border-radius: 8px;
  color: var(--text-muted);
  text-decoration: none;
  font-size: 13.5px;
  line-height: 1.4;
  margin-bottom: 2px;
  transition: background .15s, color .15s;
}
.nav-link:hover { background: var(--bg-card); color: var(--heading); }
.nav-link.active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
  border-left: 3px solid var(--accent);
}

.main {
  padding: 26px 8px 48px;
  min-width: 0;
}

.breadcrumbs {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  font-size: 13px;
  color: var(--text-muted);
  margin-bottom: 18px;
}
.breadcrumbs a { color: var(--accent); text-decoration: none; }

.doc-article h1 {
  font-size: 30px;
  line-height: 1.25;
  color: var(--heading);
  margin: 0 0 18px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--border);
}
.doc-article h2 {
  font-size: 21px;
  color: var(--heading);
  margin: 34px 0 14px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border);
}
.doc-article h3 {
  font-size: 17px;
  color: var(--heading);
  margin: 24px 0 10px;
}
.doc-article h4 { font-size: 15px; color: var(--heading); margin: 18px 0 8px; }

.anchor-link {
  margin-left: 8px;
  color: var(--text-muted);
  text-decoration: none;
  opacity: 0;
  font-weight: 400;
  font-size: 0.85em;
}
.doc-article h1:hover .anchor-link,
.doc-article h2:hover .anchor-link,
.doc-article h3:hover .anchor-link { opacity: 1; color: var(--accent); }

.doc-article p { margin: 10px 0; }
.doc-article a { color: var(--accent); text-decoration: none; }
.doc-article a:hover { text-decoration: underline; }
.doc-article hr { border: 0; border-top: 1px solid var(--border); margin: 28px 0; }
.doc-article ul, .doc-article ol { padding-left: 22px; margin: 10px 0; }
.doc-article li { margin: 6px 0; }
.doc-article li .li-cont { margin-top: 4px; color: var(--text); }

.doc-article code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.88em;
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 5px;
  padding: 1px 5px;
  color: #7dd3fc;
  word-break: break-word;
}
html[data-theme="light"] .doc-article code { color: #1d4ed8; }

.code-block {
  margin: 14px 0;
  border-radius: 10px;
  overflow: hidden;
  border: 1px solid var(--border);
  background: var(--bg-code);
}
.code-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 6px 12px;
  background: #131c2e;
  border-bottom: 1px solid #223049;
  font-size: 12px;
  color: #94a3b8;
}
.copy-btn {
  background: #1e293b;
  color: #e2e8f0;
  border: 1px solid #334155;
  border-radius: 6px;
  padding: 2px 9px;
  font-size: 11.5px;
  cursor: pointer;
}
.copy-btn:hover { border-color: #60a5fa; color: #fff; }
.code-block pre {
  margin: 0;
  padding: 14px 16px;
  overflow-x: auto;
  color: #e2e8f0;
  font-size: 13px;
  line-height: 1.55;
}
.code-block pre code {
  background: transparent;
  border: 0;
  padding: 0;
  color: inherit;
  font-size: inherit;
  word-break: normal;
}

.table-wrap {
  margin: 16px 0;
  overflow-x: auto;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--bg-elevated);
}
.doc-article table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.8px;
}
.doc-article th, .doc-article td {
  padding: 10px 13px;
  border-bottom: 1px solid var(--border);
  vertical-align: top;
}
.doc-article th {
  background: var(--bg-card);
  color: var(--heading);
  font-weight: 600;
  white-space: nowrap;
}
.doc-article tr:last-child td { border-bottom: 0; }
.doc-article tbody tr:hover { background: color-mix(in srgb, var(--accent-soft) 50%, transparent); }

.callout {
  margin: 16px 0;
  padding: 12px 16px;
  border-radius: 10px;
  border-left: 4px solid var(--accent);
  background: var(--bg-card);
}
.callout.callout-warn { border-left-color: var(--amber); }
.callout p { margin: 4px 0; }

.formula-card {
  margin: 16px 0;
  padding: 14px 18px;
  border-radius: 10px;
  background: var(--bg-card);
  border: 1px solid var(--border);
}
.formula-title { font-size: 12px; color: var(--text-muted); margin-bottom: 6px; }
.formula-expr {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 15px;
  font-weight: 600;
  color: var(--heading);
  overflow-x: auto;
}

.doc-figure {
  margin: 18px 0;
  padding: 10px;
  border-radius: 12px;
  border: 1px solid var(--border);
  background: var(--bg-elevated);
  text-align: center;
}
.doc-figure img {
  max-width: 100%;
  height: auto;
  border-radius: 8px;
  display: block;
  margin: 0 auto;
  cursor: zoom-in;
}
.doc-figure figcaption {
  margin-top: 8px;
  font-size: 12.5px;
  color: var(--text-muted);
}

.mermaid-card {
  margin: 16px 0;
  padding: 14px;
  border-radius: 12px;
  border: 1px solid var(--border);
  background: #0f172a;
  overflow-x: auto;
}
.mermaid-card svg { max-width: 100%; height: auto; display: block; margin: 0 auto; }
.mermaid-src { margin-top: 8px; font-size: 12px; color: #94a3b8; }
.mermaid-src pre { margin: 8px 0 0; overflow-x: auto; }

.toc {
  position: sticky;
  top: var(--topbar-h);
  height: calc(100vh - var(--topbar-h));
  overflow-y: auto;
  padding: 24px 0 40px 10px;
}
.toc-title {
  font-size: 12px;
  font-weight: 700;
  color: var(--text-muted);
  margin-bottom: 10px;
}
.toc ul { list-style: none; margin: 0; padding: 0; border-left: 1px solid var(--border); }
.toc li a {
  display: block;
  padding: 4px 10px;
  font-size: 12.5px;
  color: var(--text-muted);
  text-decoration: none;
  line-height: 1.45;
}
.toc li.toc-l3 a { padding-left: 20px; font-size: 12px; }
.toc li a:hover, .toc li a.is-current { color: var(--accent); border-left: 2px solid var(--accent); margin-left: -1px; }

.doc-pager {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  margin-top: 38px;
  padding-top: 22px;
  border-top: 1px solid var(--border);
}
.pager-card {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 14px 16px;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--bg-elevated);
  text-decoration: none;
  color: var(--text);
  transition: border-color .15s;
}
.pager-card:hover { border-color: var(--accent); }
.pager-next { text-align: right; }
.pager-dir { font-size: 12px; color: var(--accent); }
.pager-card small { font-size: 12px; color: var(--text-muted); }

.doc-footer {
  margin-top: 28px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  font-size: 12.5px;
  color: var(--text-muted);
}

.search-modal[hidden], .lightbox[hidden] { display: none; }
.search-modal {
  position: fixed;
  inset: 0;
  z-index: 80;
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding-top: 9vh;
}
.search-backdrop, .lightbox-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(2, 6, 23, 0.72);
  backdrop-filter: blur(4px);
}
.search-dialog {
  position: relative;
  z-index: 1;
  width: min(680px, 92vw);
  max-height: 75vh;
  display: flex;
  flex-direction: column;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: 14px;
  box-shadow: var(--shadow);
  overflow: hidden;
}
.search-input-wrap {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
  border-bottom: 1px solid var(--border);
}
.search-input-wrap input {
  flex: 1;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--heading);
  font-size: 15px;
}
.search-close {
  background: var(--bg-card);
  border: 1px solid var(--border);
  color: var(--text-muted);
  border-radius: 6px;
  padding: 3px 8px;
  cursor: pointer;
}
.search-results { overflow-y: auto; padding: 10px; }
.search-empty { padding: 24px 12px; text-align: center; color: var(--text-muted); font-size: 13.5px; }
.search-item {
  display: block;
  padding: 10px 12px;
  border-radius: 9px;
  text-decoration: none;
  color: var(--text);
  border: 1px solid transparent;
}
.search-item:hover { background: var(--bg-card); border-color: var(--border); }
.search-item-head { display: flex; justify-content: space-between; gap: 8px; font-weight: 600; color: var(--heading); }
.search-item-group { font-size: 11.5px; color: var(--accent); font-weight: 500; }
.search-item-snippet { font-size: 12.5px; color: var(--text-muted); margin-top: 3px; }
.search-item mark { background: rgba(59, 130, 246, 0.3); color: var(--heading); border-radius: 3px; padding: 0 2px; }

.lightbox {
  position: fixed;
  inset: 0;
  z-index: 90;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}
.lightbox-frame {
  position: relative;
  z-index: 1;
  margin: 0;
  max-width: 94vw;
  max-height: 92vh;
  display: flex;
  flex-direction: column;
  align-items: center;
}
.lightbox-frame img {
  max-width: 92vw;
  max-height: 84vh;
  border-radius: 10px;
  border: 1px solid var(--border);
  box-shadow: var(--shadow);
}
.lightbox-frame figcaption { color: #e2e8f0; margin-top: 10px; font-size: 13px; }
.lightbox-close {
  position: fixed;
  top: 16px;
  right: 20px;
  background: #1e293b;
  color: #fff;
  border: 1px solid #475569;
  border-radius: 999px;
  width: 36px;
  height: 36px;
  cursor: pointer;
  font-size: 16px;
}

@media (max-width: 1180px) {
  .layout { grid-template-columns: 250px minmax(0, 1fr); }
  .toc { display: none; }
}
@media (max-width: 860px) {
  .menu-toggle { display: inline-flex; }
  .role-tabs { display: none; }
  .brand-sub { display: none; }
  .layout { grid-template-columns: 1fr; padding: 0 14px; }
  .sidebar {
    position: fixed;
    left: 0;
    top: var(--topbar-h);
    width: 280px;
    background: var(--bg-elevated);
    z-index: 50;
    padding: 18px;
    transform: translateX(-105%);
    transition: transform .2s ease;
    box-shadow: var(--shadow);
  }
  .sidebar.is-open { transform: translateX(0); }
  .doc-pager { grid-template-columns: 1fr; }
}
`;

const APP_JS = `(function () {
  var root = document.documentElement;
  var isEn = (root.getAttribute("lang") || "").toLowerCase().indexOf("en") === 0;
  var themeBtn = document.getElementById("themeToggle");
  if (themeBtn) {
    themeBtn.addEventListener("click", function () {
      var cur = root.getAttribute("data-theme") === "light" ? "light" : "dark";
      var next = cur === "light" ? "dark" : "light";
      root.setAttribute("data-theme", next);
      try { localStorage.setItem("hyperrelay.manual.theme", next); } catch (e) {}
    });
  }

  var menuBtn = document.getElementById("menuToggle");
  var sidebar = document.getElementById("sidebar");
  if (menuBtn && sidebar) {
    menuBtn.addEventListener("click", function () {
      sidebar.classList.toggle("is-open");
    });
    sidebar.querySelectorAll("a").forEach(function (a) {
      a.addEventListener("click", function () { sidebar.classList.remove("is-open"); });
    });
  }

  // Role filter tabs
  var roleTabs = document.querySelectorAll(".role-tab");
  var navGroups = document.querySelectorAll(".nav-group");
  roleTabs.forEach(function (btn) {
    btn.addEventListener("click", function () {
      var role = btn.getAttribute("data-role");
      roleTabs.forEach(function (b) { b.classList.toggle("is-active", b === btn); });
      navGroups.forEach(function (grp) {
        var g = grp.getAttribute("data-group");
        var show = role === "all" || g === "overview" || g === role;
        grp.classList.toggle("is-hidden", !show);
      });
    });
  });

  // Copy buttons
  document.querySelectorAll("[data-copy]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var codeEl = btn.closest(".code-block").querySelector("pre code");
      if (!codeEl) return;
      var text = codeEl.textContent || "";
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () {
          btn.textContent = isEn ? "Copied" : "已复制";
          setTimeout(function () { btn.textContent = isEn ? "Copy" : "复制"; }, 1400);
        });
      }
    });
  });

  // Image Lightbox
  var lightbox = document.getElementById("lightbox");
  var lightboxImg = document.getElementById("lightboxImg");
  var lightboxCaption = document.getElementById("lightboxCaption");
  document.querySelectorAll("img[data-zoomable]").forEach(function (img) {
    img.addEventListener("click", function () {
      lightboxImg.src = img.src;
      lightboxImg.alt = img.alt;
      lightboxCaption.textContent = img.alt || "";
      lightbox.hidden = false;
    });
  });
  document.querySelectorAll("[data-close-lightbox]").forEach(function (el) {
    el.addEventListener("click", function () { lightbox.hidden = true; });
  });

  // Client-side full-text search
  var searchModal = document.getElementById("searchModal");
  var searchTrigger = document.getElementById("searchTrigger");
  var searchInput = document.getElementById("searchInput");
  var searchResults = document.getElementById("searchResults");
  var rootPrefix = document.body.getAttribute("data-root-prefix") || "";

  function openSearch() {
    searchModal.hidden = false;
    setTimeout(function () { searchInput.focus(); }, 20);
  }
  function closeSearch() { searchModal.hidden = true; }

  if (searchTrigger) searchTrigger.addEventListener("click", openSearch);
  document.querySelectorAll("[data-close-search]").forEach(function (el) {
    el.addEventListener("click", closeSearch);
  });

  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      openSearch();
    } else if (e.key === "Escape") {
      closeSearch();
      if (lightbox) lightbox.hidden = true;
    }
  });

  function escHtml(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  function runSearch(q) {
    var query = (q || "").trim();
    if (!query) {
      searchResults.innerHTML = isEn
        ? '<div class="search-empty">Type 1 or more keywords to search across all User Manual and Admin Manual chapters.</div>'
        : '<div class="search-empty">输入 1 个以上关键词开始全文检索（支持用户手册与管理员手册所有章节及字段）。</div>';
      return;
    }
    var data = window.__HYPERRELAY_SEARCH__ || [];
    var ql = query.toLowerCase();
    var hits = [];
    for (var i = 0; i < data.length; i++) {
      var item = data[i];
      var hay = (item.title + " " + item.headings + " " + item.text).toLowerCase();
      var pos = hay.indexOf(ql);
      if (pos !== -1) {
        var score = item.title.toLowerCase().indexOf(ql) !== -1 ? 3 : item.headings.toLowerCase().indexOf(ql) !== -1 ? 2 : 1;
        var textIdx = item.text.toLowerCase().indexOf(ql);
        var start = Math.max(0, (textIdx === -1 ? 0 : textIdx) - 36);
        var slice = item.text.slice(start, start + 110);
        if (start > 0) slice = "…" + slice;
        if (start + 110 < item.text.length) slice += "…";
        hits.push({ item: item, score: score, snippet: slice });
      }
    }
    hits.sort(function (a, b) { return b.score - a.score; });
    if (hits.length === 0) {
      searchResults.innerHTML = isEn
        ? '<div class="search-empty">No matches found for “' + escHtml(query) + '”. Try a shorter keyword.</div>'
        : '<div class="search-empty">未找到匹配「' + escHtml(query) + '」的内容，请尝试更短的关键词。</div>';
      return;
    }
    var escRe = query.replace(/[.*+?^\${}()|[\\]\\\\]/g, "\\\\$&");
    var rx = new RegExp("(" + escRe + ")", "ig");
    searchResults.innerHTML = hits.slice(0, 12).map(function (h) {
      var href = rootPrefix + h.item.url;
      var parts = h.snippet.split(rx);
      var snip = parts.map(function (part, pi) {
        return pi % 2 === 1 ? "<mark>" + escHtml(part) + "</mark>" : escHtml(part);
      }).join("");
      return '<a class="search-item" href="' + href + '">' +
        '<div class="search-item-head"><span>' + escHtml(h.item.title) + '</span><span class="search-item-group">' + escHtml(h.item.groupLabel) + '</span></div>' +
        '<div class="search-item-snippet">' + snip + '</div></a>';
    }).join("");
  }

  if (searchInput) {
    searchInput.addEventListener("input", function () { runSearch(searchInput.value); });
  }

  // TOC active heading spy
  var tocLinks = Array.from(document.querySelectorAll(".toc a"));
  if (tocLinks.length > 0 && "IntersectionObserver" in window) {
    var obs = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) {
          var id = "#" + entry.target.id;
          tocLinks.forEach(function (a) {
            a.classList.toggle("is-current", a.getAttribute("href") === id);
          });
        }
      });
    }, { rootMargin: "-70px 0px -75% 0px" });
    document.querySelectorAll(".doc-article h2, .doc-article h3").forEach(function (h) {
      obs.observe(h);
    });
  }
})();
`;

async function main() {
  // Clean & recreate site directory
  fs.rmSync(SITE_ROOT, { recursive: true, force: true });
  fs.mkdirSync(SHOTS_DST, { recursive: true });
  fs.mkdirSync(path.join(SITE_ROOT, "user"), { recursive: true });
  fs.mkdirSync(path.join(SITE_ROOT, "admin"), { recursive: true });
  fs.mkdirSync(path.join(SITE_ROOT, "en"), { recursive: true });
  fs.mkdirSync(path.join(SITE_ROOT, "en", "user"), { recursive: true });
  fs.mkdirSync(path.join(SITE_ROOT, "en", "admin"), { recursive: true });

  // Copy screenshots
  for (const file of fs.readdirSync(SHOTS_SRC)) {
    if (file.endsWith(".png") || file.endsWith(".jpg")) {
      fs.copyFileSync(path.join(SHOTS_SRC, file), path.join(SHOTS_DST, file));
    }
  }

  // Read all markdown & collect Mermaid blocks
  const rawDocs = new Map();
  const mermaidBlocks = [];
  for (const page of DOC_PAGES) {
    const abs = path.resolve(MANUAL_ROOT, page.src);
    const md = fs.readFileSync(abs, "utf8");
    rawDocs.set(page.out, { page, abs, md });
    for (const m of md.matchAll(/```mermaid\r?\n([\s\S]*?)```/g)) {
      const code = m[1].trim();
      if (!mermaidBlocks.includes(code)) mermaidBlocks.push(code);
    }
  }

  const mermaidSvgs = await preRenderMermaid(mermaidBlocks);

  const searchIndexZh = [];
  const searchIndexEn = [];

  for (const lang of ["zh", "en"]) {
    const langPages = DOC_PAGES.filter((p) => p.lang === lang);
    const targetIndex = lang === "en" ? searchIndexEn : searchIndexZh;
    for (let idx = 0; idx < langPages.length; idx++) {
      const page = langPages[idx];
      const { abs, md } = rawDocs.get(page.out);
      const parsed = parseMarkdown(md, abs, page.out, mermaidSvgs, lang);
      const html = buildPageHtml(page, parsed, langPages, idx);
      fs.writeFileSync(path.join(SITE_ROOT, page.out), html, "utf8");

      targetIndex.push({
        url: page.out,
        title: parsed.title || page.shortTitle,
        groupLabel: page.groupLabel,
        headings: parsed.toc.map((t) => t.text).join(" "),
        text: stripMdForSearch(md),
      });
    }
  }

  fs.writeFileSync(path.join(ASSETS_DST, "style.css"), STYLE_CSS, "utf8");
  fs.writeFileSync(path.join(ASSETS_DST, "app.js"), APP_JS, "utf8");
  fs.writeFileSync(
    path.join(ASSETS_DST, "search-data.js"),
    `window.__HYPERRELAY_SEARCH__ = ${JSON.stringify(searchIndexZh)};\n`,
    "utf8"
  );
  fs.writeFileSync(
    path.join(ASSETS_DST, "search-index.json"),
    JSON.stringify(searchIndexZh, null, 2),
    "utf8"
  );
  fs.writeFileSync(
    path.join(ASSETS_DST, "search-data-en.js"),
    `window.__HYPERRELAY_SEARCH__ = ${JSON.stringify(searchIndexEn)};\n`,
    "utf8"
  );
  fs.writeFileSync(
    path.join(ASSETS_DST, "search-index-en.json"),
    JSON.stringify(searchIndexEn, null, 2),
    "utf8"
  );

  console.log(
    `Built bilingual static online help site into ${SITE_ROOT} (${DOC_PAGES.length} HTML pages: ${searchIndexZh.length} ZH + ${searchIndexEn.length} EN, ${fs.readdirSync(SHOTS_DST).length} screenshots).`
  );
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
