const { execFileSync } = require('node:child_process');
const { realpathSync } = require('node:fs');
const path = require('node:path');

const origin = new URL(process.env.CONSOLE_TEST_BASE);
const ADMIN_PASSWORD = process.env.CONSOLE_TEST_PASSWORD;
const ARTIFACT_DIR = realpathSync(process.env.CONSOLE_TEST_ARTIFACTS);
const database = path.join(ARTIFACT_DIR, 'test.db');

if (process.platform !== 'linux' || origin.protocol !== 'http:' || origin.hostname !== '127.0.0.1' ||
    !origin.port || !ADMIN_PASSWORD || !path.basename(ARTIFACT_DIR).startsWith('station-')) {
  throw new Error('Use the Linux station runner with a disposable local Master');
}

// SQL fixtures use the existing scripts' Python snippets against the database
// created by the runner. Never execute their original remote commands.
async function execRemote(command) {
  const prefix = 'python3 -c "';
  const sql = command.trim();
  const legacyDatabase = "'/opt/hyperrelay/data/data.db'";
  if (!sql.startsWith(prefix) || !sql.endsWith('"') || !sql.includes(legacyDatabase) ||
      realpathSync(database) !== database) {
    throw new Error('Invalid isolated SQLite fixture');
  }
  const code = sql.slice(prefix.length, -1).replace(/\\(["\\$\x60])/g, '$1')
    .replaceAll(legacyDatabase, JSON.stringify(database));
  const stdout = execFileSync('python3', ['-c', code], { encoding: 'utf8', timeout: 5000 });
  return { stdout };
}

async function verifyPage(page, { headings = [], buttons = [], fields = [], columns = [], text = [] }) {
  return page.waitForFunction(checks => {
    const main = document.querySelector('.page-body');
    if (!main) return false;
    const has = (selector, expected) =>
      expected.every(label => [...main.querySelectorAll(selector)].some(node => {
        const text = node.innerText.trim();
        const aria = selector === 'button' ? (node.getAttribute('aria-label') || '') : '';
        return text.includes(label) || aria.includes(label);
      }));
    return has('h1, h2', checks.headings) && has('button', checks.buttons) &&
      has('th', checks.columns) && checks.text.every(label => main.innerText.includes(label)) &&
      checks.fields.every(name => main.querySelector(`[name="${CSS.escape(name)}"]`));
  }, { timeout: 10000 }, { headings, buttons, fields, columns, text });
}

module.exports = {
  ADMIN_PASSWORD, ARTIFACT_DIR, BASE_URL: origin.origin,
  CHROME_PATH: process.env.CONSOLE_TEST_CHROMIUM || '/usr/bin/chromium', execRemote, verifyPage,
};
