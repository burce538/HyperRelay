const fs = require('fs');
const path = require('path');

const { runStation1Test } = require('./station1_auth_flow.js');
const { runStation2Test } = require('./station2_profile_flow.js');
const { runStation3Test } = require('./station3_dashboard_flow.js');
const { runStation4Test } = require('./station4_shop_orders_flow.js');
const { runStation5Test } = require('./station5_device_group_flow.js');
const { runStation6Test } = require('./station6_forward_rules_flow.js');
const { runStation7Test } = require('./station7_admin_main_flow.js');
const { runStation8Test } = require('./station8_admin_settings_flow.js');
const { runStation9Test } = require('./station9_admin_push_settings_flow.js');
const { runStation10Test } = require('./station10_admin_users_flow.js');
const { runStation11Test } = require('./station11_admin_user_groups_flow.js');
const { runStation12Test } = require('./station12_admin_orders_flow.js');
const { runStation13Test } = require('./station13_admin_plans_flow.js');
const { runStation14Test } = require('./station14_admin_redeem_flow.js');
const { runStation15Test } = require('./station15_admin_device_group_flow.js');
const { runStation16Test } = require('./station16_admin_afflog_flow.js');
const { runStation17Test } = require('./station17_user_info_flow.js');
const { runStation18Test } = require('./station18_dashboard_flow.js');

async function main() {
  console.log('================================================================================');
  console.log('   HYPERRELAY FULL SYSTEM INTEGRATION SUITE (STATIONS 1 TO 18 EXHAUSTIVE RUN)    ');
  console.log('================================================================================\n');

  const stations = [
    { name: 'Station 1: Auth & User Session Flow', fn: runStation1Test },
    { name: 'Station 2: User Profile & Affiliates Flow', fn: runStation2Test },
    { name: 'Station 3: Dashboard & System Notice Flow', fn: runStation3Test },
    { name: 'Station 4: Shop, Plans, Orders & Redeem Flow', fn: runStation4Test },
    { name: 'Station 5: Device Group & Group Access Gate Flow', fn: runStation5Test },
    { name: 'Station 6: Forward Rules & Lifecycle Flow', fn: runStation6Test },
    { name: 'Station 7: Admin Main & Stats Telemetry Flow', fn: runStation7Test },
    { name: 'Station 8: Admin Site Settings & Policy Flow', fn: runStation8Test },
    { name: 'Station 9: Admin Push & Telegram Bot Integration Flow', fn: runStation9Test },
    { name: 'Station 10: Admin User Management & Cross-System Control', fn: runStation10Test },
    { name: 'Station 11: Admin User Groups & Access Policy Control', fn: runStation11Test },
    { name: 'Station 12: Admin Orders Management & Accounting Audit', fn: runStation12Test },
    { name: 'Station 13: Admin Plans Management & Cascading Sync Audit', fn: runStation13Test },
    { name: 'Station 14: Admin Redeem Codes & Shop Voucher Lifecycle', fn: runStation14Test },
    { name: 'Station 15: Admin Device Groups & Node Lifecycle Audit', fn: runStation15Test },
    { name: 'Station 16: Admin Affiliate Logs & Commission Accounting Audit', fn: runStation16Test },
    { name: 'Station 17: User Profile & Account Settings Audit', fn: runStation17Test },
    { name: 'Station 18: Dashboard & System Telemetry Audit', fn: runStation18Test },
  ];

  const suiteResults = [];
  let allPassed = true;

  for (let i = 0; i < stations.length; i++) {
    const s = stations[i];
    console.log(`\n>>>>>>>>>> RUNNING [${i + 1}/${stations.length}] ${s.name} >>>>>>>>>>\n`);
    const startTime = Date.now();
    try {
      const res = await s.fn();
      const durationMs = Date.now() - startTime;
      suiteResults.push({
        stationNum: i + 1,
        stationName: s.name,
        passed: true,
        durationMs,
        results: res.results || []
      });
      console.log(`\n[PASS] [${i + 1}/${stations.length}] ${s.name} completed successfully in ${(durationMs / 1000).toFixed(2)}s\n`);
    } catch (err) {
      const durationMs = Date.now() - startTime;
      allPassed = false;
      suiteResults.push({
        stationNum: i + 1,
        stationName: s.name,
        passed: false,
        durationMs,
        error: err.message,
        stack: err.stack,
        results: []
      });
      console.error(`\n[FAIL] [${i + 1}/${stations.length}] ${s.name} failed after ${(durationMs / 1000).toFixed(2)}s: ${err.message}\n`);
      break;
    }
  }

  console.log('\n================================================================================');
  console.log('                         MASTER SUITE EXECUTION SUMMARY                         ');
  console.log('================================================================================');
  let totalTests = 0;
  suiteResults.forEach(r => {
    const itemCount = r.results.length;
    totalTests += itemCount;
    const mark = r.passed ? '✓ PASS' : '✗ FAIL';
    console.log(`${mark} | Station ${r.stationNum}: ${r.stationName} (${itemCount} verified flows, ${(r.durationMs / 1000).toFixed(2)}s)`);
  });

  console.log('--------------------------------------------------------------------------------');
  console.log(`Overall Result : ${allPassed ? 'ALL STATIONS PASSED (100%)' : 'SOME STATIONS FAILED'}`);
  console.log(`Total Stations : ${suiteResults.length} / ${stations.length} executed`);
  console.log(`Total Flows    : ${totalTests} verified upstream/downstream integrations`);
  console.log('================================================================================\n');

  // Save execution json
  const outPath = path.join(__dirname, 'latest_run_summary.json');
  fs.writeFileSync(outPath, JSON.stringify(suiteResults, null, 2), 'utf8');
  console.log(`Saved detailed run report to: ${outPath}`);

  if (!allPassed) {
    process.exit(1);
  }
}

if (require.main === module) {
  main().catch(err => {
    console.error('Master runner uncaught fatal error:', err);
    process.exit(1);
  });
}

module.exports = { main };
