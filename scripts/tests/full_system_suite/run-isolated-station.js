const fs = require('node:fs');
const path = require('node:path');
const { ARTIFACT_DIR, BASE_URL } = require('./linux-fixture.js');

const file = process.argv[2];
if (!/^station[1-9][0-9]*_[a-z0-9_]+\.js$/.test(file)) throw new Error('Invalid station file');
const station = Number(file.match(/^station(\d+)/)[1]);
const fetchFromStation = globalThis.fetch;
const allowedOrigins = [BASE_URL, process.env.CONSOLE_TEST_GATEWAY].filter(Boolean);
globalThis.fetch = (input, options) => {
  if (!allowedOrigins.includes(new URL(input instanceof Request ? input.url : input).origin)) {
    throw new Error('Station can only contact its isolated Master');
  }
  return fetchFromStation(input, { ...options, redirect: 'error' });
};

async function main() {
  const name = 'runStation' + station + 'Test';
  const result = await require('./' + file)[name]();
  const passed = result.results.filter(test => test.status === 'PASS').length;
  const failed = result.results.filter(test => test.status === 'FAIL').length;
  const incomplete = result.results.length - passed - failed;
  const checks = result.results.map(({ feature, status }) => ({ feature, status }));
  fs.writeFileSync(path.join(ARTIFACT_DIR, 'result.json'), JSON.stringify({ station, passed, failed, incomplete, checks }, null, 2));
  console.log(`STATION ${station}  passed=${passed} failed=${failed} incomplete=${incomplete}`);
  process.exitCode = failed || incomplete || !passed ? 1 : 0;
}

main().catch(error => {
  fs.writeFileSync(path.join(ARTIFACT_DIR, 'result.json'), JSON.stringify({ station, failed: 1, error: error.message }));
  console.error(`STATION ${station} FAILED: ${error.message}`);
  process.exit(1);
});
