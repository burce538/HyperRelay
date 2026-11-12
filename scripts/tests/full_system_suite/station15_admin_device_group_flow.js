const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation15Test() {
  console.log('================================================================');
  console.log('>>> [STATION 15] Admin Device Groups & Node Lifecycle Audit <<<');
  console.log('================================================================');

  const results = [];
  function record(feature, upstream, downstream, status, details) {
    results.push({ feature, upstream, downstream, status, details });
    console.log(`[${status}] ${feature} | Upstream: ${upstream} -> Downstream: ${downstream} (${details})`);
  }

  // 1. Admin Login
  const adminLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || "") })
  });
  const authAdmin = (await adminLoginRes.json()).data;

  // 2. Setup Dedicated Downstream Test User with Forward Rule Permissions
  const testUsername = `s15_user_${Date.now().toString().slice(-6)}`;
  const testPassword = 'Password123!';
  await (await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: testPassword })
  })).json();

  const testLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: testPassword })
  })).json();
  const authTestUser = testLoginRes.data;

  // Extract test UID and grant max_rules=10 and group_id=1
  const testUserDbSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(json.dumps(c.execute('SELECT id FROM users WHERE username=\\'${testUsername}\\'').fetchone()))"`;
  const [testUid] = JSON.parse((await execRemote(testUserDbSql)).stdout.trim());
  await fetch(`${BASE_URL}/api/v1/admin/user/${testUid}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ max_rules: 10, group_id: 1 })
  });
  console.log(`Setup Test User #${testUid} (${testUsername}) with max_rules=10, group_id=1`);

  const createdDeviceGroupIDs = [];
  const createdRuleIDs = [];
  let testFolderID = null;

  try {
    // --- 1. Testing Device Group List Query & DB Consistency ---
    console.log('\n--- 1. Testing Device Group List Query & DB Consistency ---');
    const listRes = await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      headers: { 'Authorization': authAdmin }
    });
    const listData = await listRes.json();
    const dbCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM device_groups').fetchone()[0])"`;
    const dbCount = parseInt((await execRemote(dbCountSql)).stdout.trim(), 10);

    if (listData.code === 0 && listData.count === dbCount && Array.isArray(listData.data)) {
      record('Device Group List Query', 'GET /api/v1/admin/devicegroup', 'DB device_groups count & array consistency', 'PASS', `Total device groups=${listData.count} matching DB count (${dbCount})`);
    } else {
      record('Device Group List Query', 'GET /api/v1/admin/devicegroup', 'DB device_groups count & array consistency', 'FAIL', `Mismatch: API count=${listData.count}, DB count=${dbCount}`);
      throw new Error('Device group list query failed');
    }

    // --- 2. Testing Empty Device Group Name Validation Gate ---
    console.log('\n--- 2. Testing Empty Device Group Name Validation Gate ---');
    const emptyNameRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: '   ', type: 'in' })
    })).json();

    if (emptyNameRes.code !== 0 && emptyNameRes.msg.includes('设备组名称不能为空')) {
      record('Device Group Name Guard', 'PUT /api/v1/admin/devicegroup (empty name)', 'Validation Guard', 'PASS', `Empty name correctly rejected: "${emptyNameRes.msg}"`);
    } else {
      record('Device Group Name Guard', 'PUT /api/v1/admin/devicegroup (empty name)', 'Validation Guard', 'FAIL', `Expected rejection, got: ${JSON.stringify(emptyNameRes)}`);
      throw new Error('Device group empty name guard failed');
    }

    // --- 3. Testing Full Inbound Device Group Lifecycle & Downstream Policy Enforcement ---
    console.log('\n--- 3. Testing Full Inbound Device Group Lifecycle & Downstream Policy Enforcement ---');
    const inboundName = `S15_Inbound_${Date.now().toString().slice(-6)}`;
    const createInboundRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: inboundName,
        type: 'in',
        port_range: '35000-35005',
        allowed_out: '20', // Only allow VM2-出口落地节点 (ID 20)
        config: JSON.stringify({ direct_policy: 0 }), // 0: 禁止直出，必须选出口
        enable_for_gid: '1',
        ratio: '1.50',
        connect_host: 'in.s15.internal',
        note: 'Station 15 Automated Test Inbound'
      })
    })).json();

    if (createInboundRes.code !== 0 || !createInboundRes.data || !createInboundRes.data.id) {
      throw new Error(`Failed to create inbound device group: ${JSON.stringify(createInboundRes)}`);
    }
    const testInboundId = createInboundRes.data.id;
    const testInboundToken = createInboundRes.data.token;
    createdDeviceGroupIDs.push(testInboundId);
    record('Inbound Node Creation', 'PUT /api/v1/admin/devicegroup (type: in)', 'DB device_groups record & Token', 'PASS', `Created Inbound #${testInboundId} (${inboundName}) port_range=35000-35005, allowed_out=20, direct_policy=0`);

    // Downstream 3a: Port Range Constraint Enforcement
    console.log('Testing downstream 3a: Port range constraint...');
    const illegalPortRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_IllegalPort',
        device_group_in: testInboundId,
        device_group_out: 20,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp',
        listen_port: 19020 // Outside 35000-35005
      })
    })).json();

    if (illegalPortRes.code !== 0 && illegalPortRes.msg.includes('不在入口节点允许的端口范围')) {
      record('Port Range Guard', 'PUT /api/v1/user/forward (listen_port: 19020 outside 35000-35005)', 'Port Allocation Gate', 'PASS', `Rejected out-of-range port: "${illegalPortRes.msg}"`);
    } else {
      record('Port Range Guard', 'PUT /api/v1/user/forward (listen_port: 19020 outside 35000-35005)', 'Port Allocation Gate', 'FAIL', `Expected port range rejection, got: ${JSON.stringify(illegalPortRes)}`);
      throw new Error('Port range guard failed');
    }

    // Auto-allocate port within range
    const autoPortRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_AutoPort',
        device_group_in: testInboundId,
        device_group_out: 20,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
        // listen_port omitted -> triggers AllocatePort
      })
    })).json();

    if (autoPortRes.code === 0 && autoPortRes.data && autoPortRes.data.listen_port >= 35000 && autoPortRes.data.listen_port <= 35005) {
      createdRuleIDs.push(autoPortRes.data.id);
      record('Port Auto-Allocation in Range', 'PUT /api/v1/user/forward (listen_port: 0)', 'service.AllocatePort', 'PASS', `Successfully allocated listen_port ${autoPortRes.data.listen_port} within range [35000-35005]`);
    } else {
      record('Port Auto-Allocation in Range', 'PUT /api/v1/user/forward (listen_port: 0)', 'service.AllocatePort', 'FAIL', `Expected port in [35000-35005], got: ${JSON.stringify(autoPortRes)}`);
      throw new Error('Port auto-allocation in range failed');
    }

    // Downstream 3b: direct_policy: 0 (Forbidden direct forward)
    console.log('Testing downstream 3b: direct_policy: 0 forbidden direct...');
    const forbiddenDirectRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_ForbiddenDirect',
        device_group_in: testInboundId,
        device_group_out: 0, // Direct forward
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (forbiddenDirectRes.code !== 0 && forbiddenDirectRes.msg.includes('禁止直接转发')) {
      record('Direct Policy Forbidden Gate', 'direct_policy: 0 <-> PUT /api/v1/user/forward (out: 0)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked direct forwarding on policy 0: "${forbiddenDirectRes.msg}"`);
    } else {
      record('Direct Policy Forbidden Gate', 'direct_policy: 0 <-> PUT /api/v1/user/forward (out: 0)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected direct policy rejection, got: ${JSON.stringify(forbiddenDirectRes)}`);
      throw new Error('Direct policy forbidden gate failed');
    }

    // Downstream 3c: allowed_out constraint (only allow 20)
    console.log('Testing downstream 3c: allowed_out constraint...');
    // Create an unallowed outbound node (enable_for_gid: "1") that is NOT ID 20
    const unallowedOutNodeRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: `S15_Outbound_NotAllowed_${Date.now().toString().slice(-4)}`,
        type: 'out',
        enable_for_gid: '1'
      })
    })).json();
    const testUnallowedOutId = unallowedOutNodeRes.data.id;
    createdDeviceGroupIDs.push(testUnallowedOutId);

    const unallowedOutRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_UnallowedOut',
        device_group_in: testInboundId,
        device_group_out: testUnallowedOutId, // Not in allowed_out "20"
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (unallowedOutRes.code !== 0 && unallowedOutRes.msg.includes('不在允许列表中')) {
      record('Allowed Outbound Constraint Gate', 'allowed_out: "20" <-> PUT /api/v1/user/forward (out: 30)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked unallowed outbound group: "${unallowedOutRes.msg}"`);
    } else {
      record('Allowed Outbound Constraint Gate', 'allowed_out: "20" <-> PUT /api/v1/user/forward (out: 30)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected allowed_out rejection, got: ${JSON.stringify(unallowedOutRes)}`);
      throw new Error('Allowed out constraint gate failed');
    }

    // --- 4. Testing Inbound Direct Policy: 2 (Mandatory Direct Forward) Gate ---
    console.log('\n--- 4. Testing Inbound Direct Policy: 2 (Mandatory Direct Forward) Gate ---');
    await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testInboundId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        config: JSON.stringify({ direct_policy: 2 }) // 2: 强制直出，不能选出口
      })
    });

    const forbiddenOutOnMandatoryDirectRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_ForcedDirect_WithOut',
        device_group_in: testInboundId,
        device_group_out: 20, // Assigned outbound on mandatory direct
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (forbiddenOutOnMandatoryDirectRes.code !== 0 && forbiddenOutOnMandatoryDirectRes.msg.includes('强制直接转发，无需且不能指定出口节点')) {
      record('Mandatory Direct Policy Gate', 'direct_policy: 2 <-> PUT /api/v1/user/forward (out: 20)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked outbound specification on mandatory direct: "${forbiddenOutOnMandatoryDirectRes.msg}"`);
    } else {
      record('Mandatory Direct Policy Gate', 'direct_policy: 2 <-> PUT /api/v1/user/forward (out: 20)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected mandatory direct rejection, got: ${JSON.stringify(forbiddenOutOnMandatoryDirectRes)}`);
      throw new Error('Mandatory direct policy gate failed');
    }

    // Create direct rule on policy 2
    const forcedDirectPermittedRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_ForcedDirect_Success',
        device_group_in: testInboundId,
        device_group_out: 0, // Direct
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (forcedDirectPermittedRes.code === 0 && forcedDirectPermittedRes.data) {
      createdRuleIDs.push(forcedDirectPermittedRes.data.id);
      record('Mandatory Direct Rule Creation', 'direct_policy: 2 <-> PUT /api/v1/user/forward (out: 0)', 'Forward Rule Creator', 'PASS', `Successfully created mandatory direct rule #${forcedDirectPermittedRes.data.id}`);
    } else {
      record('Mandatory Direct Rule Creation', 'direct_policy: 2 <-> PUT /api/v1/user/forward (out: 0)', 'Forward Rule Creator', 'FAIL', `Expected direct rule success, got: ${JSON.stringify(forcedDirectPermittedRes)}`);
      throw new Error('Mandatory direct rule creation failed');
    }

    // --- 5. Testing Outbound Device Group & Allowed In (allowed_in) Gate ---
    console.log('\n--- 5. Testing Outbound Device Group & Allowed In (allowed_in) Gate ---');
    const outboundName = `S15_Outbound_${Date.now().toString().slice(-6)}`;
    const createOutboundRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: outboundName,
        type: 'out',
        allowed_in: '10', // Only allow VM1-入口中转节点 (ID 10)
        enable_for_gid: '1',
        ratio: '1.20',
        note: 'Station 15 Automated Test Outbound'
      })
    })).json();

    if (createOutboundRes.code !== 0 || !createOutboundRes.data) {
      throw new Error(`Failed to create outbound device group: ${JSON.stringify(createOutboundRes)}`);
    }
    const testOutboundId = createOutboundRes.data.id;
    createdDeviceGroupIDs.push(testOutboundId);
    record('Outbound Node Creation', 'PUT /api/v1/admin/devicegroup (type: out)', 'DB device_groups record', 'PASS', `Created Outbound #${testOutboundId} (${outboundName}) allowed_in=10`);

    // Downstream: try with inbound 1 (not 10)
    const unallowedInRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_UnallowedIn',
        device_group_in: 1, // Node 1 is not in allowed_in "10"
        device_group_out: testOutboundId,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (unallowedInRes.code !== 0 && unallowedInRes.msg.includes('无权使用该出口')) {
      record('Allowed Inbound Constraint Gate', 'allowed_in: "10" <-> PUT /api/v1/user/forward (in: 1)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked unallowed inbound group: "${unallowedInRes.msg}"`);
    } else {
      record('Allowed Inbound Constraint Gate', 'allowed_in: "10" <-> PUT /api/v1/user/forward (in: 1)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected allowed_in rejection, got: ${JSON.stringify(unallowedInRes)}`);
      throw new Error('Allowed inbound constraint gate failed');
    }

    // Try with allowed inbound 10
    const allowedInRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_AllowedIn_Success',
        device_group_in: 10, // Matches allowed_in "10"
        device_group_out: testOutboundId,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (allowedInRes.code === 0 && allowedInRes.data) {
      createdRuleIDs.push(allowedInRes.data.id);
      record('Allowed Inbound Permitted Rule', 'allowed_in: "10" <-> PUT /api/v1/user/forward (in: 10)', 'Forward Rule Creator', 'PASS', `Successfully created rule #${allowedInRes.data.id} with allowed inbound node`);
    } else {
      record('Allowed Inbound Permitted Rule', 'allowed_in: "10" <-> PUT /api/v1/user/forward (in: 10)', 'Forward Rule Creator', 'FAIL', `Expected success with allowed inbound, got: ${JSON.stringify(allowedInRes)}`);
      throw new Error('Allowed inbound permitted rule failed');
    }

    // --- 6. Testing Agent-Only Monitor Node Guard (type: "agent") ---
    console.log('\n--- 6. Testing Agent-Only Monitor Node Guard (type: "agent") ---');
    const agentName = `S15_Agent_${Date.now().toString().slice(-6)}`;
    const createAgentRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: agentName,
        type: 'agent',
        note: 'Station 15 Agent-Only Probe'
      })
    })).json();

    if (createAgentRes.code !== 0 || !createAgentRes.data) {
      throw new Error(`Failed to create agent-only device group: ${JSON.stringify(createAgentRes)}`);
    }
    const testAgentId = createAgentRes.data.id;
    createdDeviceGroupIDs.push(testAgentId);
    record('Agent-Only Node Creation', 'PUT /api/v1/admin/devicegroup (type: agent)', 'DB device_groups record', 'PASS', `Created Agent-Only Node #${testAgentId} (${agentName})`);

    // Downstream: try as inbound
    const agentAsInboundRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_AgentIn',
        device_group_in: testAgentId,
        device_group_out: 20,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (agentAsInboundRes.code !== 0 && agentAsInboundRes.msg.includes('不可作为流量转发的入口节点')) {
      record('Agent-Only Inbound Gate', 'type: "agent" <-> PUT /api/v1/user/forward (in: agent)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked agent-only node from inbound: "${agentAsInboundRes.msg}"`);
    } else {
      record('Agent-Only Inbound Gate', 'type: "agent" <-> PUT /api/v1/user/forward (in: agent)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected agent-only inbound rejection, got: ${JSON.stringify(agentAsInboundRes)}`);
      throw new Error('Agent-only inbound gate failed');
    }

    // Downstream: try as outbound
    const agentAsOutboundRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_AgentOut',
        device_group_in: 10,
        device_group_out: testAgentId,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (agentAsOutboundRes.code !== 0 && agentAsOutboundRes.msg.includes('不可作为流量转发的出口节点')) {
      record('Agent-Only Outbound Gate', 'type: "agent" <-> PUT /api/v1/user/forward (out: agent)', 'ValidateDeviceGroupPolicy', 'PASS', `Blocked agent-only node from outbound: "${agentAsOutboundRes.msg}"`);
    } else {
      record('Agent-Only Outbound Gate', 'type: "agent" <-> PUT /api/v1/user/forward (out: agent)', 'ValidateDeviceGroupPolicy', 'FAIL', `Expected agent-only outbound rejection, got: ${JSON.stringify(agentAsOutboundRes)}`);
      throw new Error('Agent-only outbound gate failed');
    }

    // --- 7. Testing User Group Permission Gate (enable_for_gid) ---
    console.log('\n--- 7. Testing User Group Permission Gate (enable_for_gid) ---');
    // Set testInbound enable_for_gid = "999" (Test User is GroupID: 1)
    await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testInboundId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ enable_for_gid: '999' })
    });

    const gidBlockedRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_GidBlocked',
        device_group_in: testInboundId,
        device_group_out: 0,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (gidBlockedRes.code !== 0 && gidBlockedRes.msg.includes('无权使用入口节点')) {
      record('User Group Permission Gate (Reject)', 'enable_for_gid: "999" <-> User GroupID 1', 'CheckUserGroupPermission', 'PASS', `Blocked unauthorized user group: "${gidBlockedRes.msg}"`);
    } else {
      record('User Group Permission Gate (Reject)', 'enable_for_gid: "999" <-> User GroupID 1', 'CheckUserGroupPermission', 'FAIL', `Expected GID block, got: ${JSON.stringify(gidBlockedRes)}`);
      throw new Error('User group permission gate reject failed');
    }

    // Restore enable_for_gid = "1,999"
    await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testInboundId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ enable_for_gid: '1,999' })
    });

    const gidAllowedRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S15_Rule_GidAllowed',
        device_group_in: testInboundId,
        device_group_out: 0,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    if (gidAllowedRes.code === 0 && gidAllowedRes.data) {
      createdRuleIDs.push(gidAllowedRes.data.id);
      record('User Group Permission Gate (Permit)', 'enable_for_gid: "1,999" <-> User GroupID 1', 'CheckUserGroupPermission', 'PASS', `Permitted authorized user group to create rule #${gidAllowedRes.data.id}`);
    } else {
      record('User Group Permission Gate (Permit)', 'enable_for_gid: "1,999" <-> User GroupID 1', 'CheckUserGroupPermission', 'FAIL', `Expected GID permit, got: ${JSON.stringify(gidAllowedRes)}`);
      throw new Error('User group permission gate permit failed');
    }

    // --- 8. Testing Node Agent Token Reset & Client Sync Lifecycle ---
    console.log('\n--- 8. Testing Node Agent Token Reset & Client Sync Lifecycle ---');
    // First query client config v2 with initial token
    const clientCfgRes = await fetch(`${BASE_URL}/api/v1/client/config_v2?token=${testInboundToken}`);
    const clientCfg = await clientCfgRes.json();
    if (clientCfgRes.status === 200 && clientCfg && clientCfg.data && clientCfg.data.device_group && clientCfg.data.device_group.id === testInboundId) {
      record('Node Client Config Retrieval', 'GET /api/v1/client/config_v2?token=' + testInboundToken, 'Agent Config Endpoint', 'PASS', `Client config returned valid metadata for Group #${testInboundId}`);
    } else {
      record('Node Client Config Retrieval', 'GET /api/v1/client/config_v2?token=' + testInboundToken, 'Agent Config Endpoint', 'FAIL', `Expected status 200, got ${clientCfgRes.status}: ${JSON.stringify(clientCfg)}`);
      throw new Error('Client config retrieval failed');
    }

    // Reset Token via Admin API
    const resetTokenRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testInboundId}/reset_token`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin }
    })).json();

    if (resetTokenRes.code === 0 && resetTokenRes.data && resetTokenRes.data !== testInboundToken) {
      const newToken = resetTokenRes.data;
      // Verify old token is now blocked
      const oldTokenRes = await fetch(`${BASE_URL}/api/v1/client/config_v2?token=${testInboundToken}`);
      const oldTokenData = await oldTokenRes.json();
      const oldBlocked = oldTokenRes.status !== 200 || oldTokenData.code !== 0;

      // Verify new token works
      const newTokenRes = await fetch(`${BASE_URL}/api/v1/client/config_v2?token=${newToken}`);
      const newTokenData = await newTokenRes.json();
      const newAllowed = newTokenRes.status === 200 && newTokenData.data && newTokenData.data.device_group && newTokenData.data.device_group.id === testInboundId;

      if (oldBlocked && newAllowed) {
        record('Token Reset & Node Sync', `POST /api/v1/admin/devicegroup/${testInboundId}/reset_token`, 'Agent Auth Middleware', 'PASS', `Old token invalidated; new token (${newToken.slice(0, 10)}...) verified on config endpoint`);
      } else {
        record('Token Reset & Node Sync', `POST /api/v1/admin/devicegroup/${testInboundId}/reset_token`, 'Agent Auth Middleware', 'FAIL', `Old token blocked=${oldBlocked}, new token allowed=${newAllowed}`);
        throw new Error('Token reset auth verification failed');
      }
    } else {
      record('Token Reset & Node Sync', `POST /api/v1/admin/devicegroup/${testInboundId}/reset_token`, 'Agent Auth Middleware', 'FAIL', `Reset failed: ${JSON.stringify(resetTokenRes)}`);
      throw new Error('Reset token API failed');
    }

    // --- 9. Testing Traffic Clearing (reset_traffic) ---
    console.log('\n--- 9. Testing Traffic Clearing (reset_traffic) ---');
    // Inject non-zero traffic_used into DB
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('UPDATE device_groups SET traffic_used=987654321 WHERE id=${testInboundId}'); c.commit()"`);

    const resetTrafficRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/reset_traffic`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids: [testInboundId] })
    })).json();

    const trafficAfterSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT traffic_used FROM device_groups WHERE id=${testInboundId}').fetchone()[0])"`;
    const trafficAfter = parseInt((await execRemote(trafficAfterSql)).stdout.trim(), 10);

    if (resetTrafficRes.code === 0 && trafficAfter === 0) {
      record('Traffic Clearing', 'POST /api/v1/admin/devicegroup/reset_traffic', 'DB device_groups.traffic_used', 'PASS', `Traffic cleared from 987654321 to ${trafficAfter} in DB`);
    } else {
      record('Traffic Clearing', 'POST /api/v1/admin/devicegroup/reset_traffic', 'DB device_groups.traffic_used', 'FAIL', `Expected traffic 0, got: ${trafficAfter}`);
      throw new Error('Traffic clearing failed');
    }

    // --- 10. Testing Device Group Folders (Save, Bind, Filter, Delete) ---
    console.log('\n--- 10. Testing Device Group Folders (Save, Bind, Filter, Delete) ---');
    const folderName = `S15_Folder_${Date.now().toString().slice(-6)}`;
    const saveFolderRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/folder`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: folderName })
    })).json();

    if (saveFolderRes.code !== 0) {
      throw new Error(`Failed to create folder: ${JSON.stringify(saveFolderRes)}`);
    }

    // Get folder ID from list
    const folderListRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/folder`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const createdFolder = folderListRes.data && folderListRes.data.folders && folderListRes.data.folders.find(f => f.name === folderName);
    if (!createdFolder) throw new Error('Created folder not found in folder list');
    testFolderID = createdFolder.id;

    // Bind testInbound to this folder
    const bindRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/folder/bind`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ folder_id: testFolderID, item_ids: [testInboundId] })
    })).json();

    if (bindRes.code !== 0) throw new Error(`Failed to bind folder: ${JSON.stringify(bindRes)}`);

    // Verify filter by folder_id
    const filterFolderRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup?folder_id=${testFolderID}`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const inFolder = filterFolderRes.data.some(g => g.id === testInboundId);

    // Verify filter by unbound
    const filterUnboundRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup?folder_id=unbound`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const inUnbound = filterUnboundRes.data.some(g => g.id === testInboundId);

    if (inFolder && !inUnbound) {
      record('Device Group Folders Lifecycle', 'Folder Save & Bind API', 'device_group_folder_rels & Filter API', 'PASS', `Bound Group #${testInboundId} to Folder #${testFolderID} (${folderName}); filter by folder returned true, unbound returned false`);
    } else {
      record('Device Group Folders Lifecycle', 'Folder Save & Bind API', 'device_group_folder_rels & Filter API', 'FAIL', `inFolder=${inFolder}, inUnbound=${inUnbound}`);
      throw new Error('Device group folder lifecycle check failed');
    }

    // Delete folder
    await fetch(`${BASE_URL}/api/v1/admin/devicegroup/folder`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify([testFolderID])
    });
    testFolderID = null;

    // --- 11. Testing Device Group Reordering ---
    console.log('\n--- 11. Testing Device Group Reordering ---');
    const allGroupsRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const allIds = allGroupsRes.data.map(g => g.id);
    // Put testInboundId first
    const reorderedIds = [testInboundId, ...allIds.filter(id => id !== testInboundId)];
    const reorderRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup/reorder`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify(reorderedIds)
    })).json();

    const orderSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT show_order FROM device_groups WHERE id=${testInboundId}').fetchone()[0])"`;
    const testOrder = parseInt((await execRemote(orderSql)).stdout.trim(), 10);

    if (reorderRes.code === 0 && testOrder === 0) {
      record('Device Group Reorder', 'POST /api/v1/admin/devicegroup/reorder', 'DB device_groups.show_order', 'PASS', `Reordered device groups, Group #${testInboundId} show_order set to ${testOrder}`);
    } else {
      record('Device Group Reorder', 'POST /api/v1/admin/devicegroup/reorder', 'DB device_groups.show_order', 'FAIL', `Reorder failed or testOrder=${testOrder}`);
      throw new Error('Device group reorder failed');
    }

    // --- 12. Testing Device Group Deletion & Cleanup Cascade ---
    console.log('\n--- 12. Testing Device Group Deletion & Cleanup Cascade ---');
    // First cleanup forward rules attached to test groups
    for (const rId of createdRuleIDs) {
      await fetch(`${BASE_URL}/api/v1/user/forward/${rId}`, {
        method: 'DELETE',
        headers: { 'Authorization': authTestUser }
      });
    }
    createdRuleIDs.length = 0;

    const deleteDgsRes = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids: createdDeviceGroupIDs })
    })).json();

    const checkSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM device_groups WHERE id IN (${createdDeviceGroupIDs.join(',')})').fetchone()[0])"`;
    const remainingCount = parseInt((await execRemote(checkSql)).stdout.trim(), 10);

    if (deleteDgsRes.code === 0 && remainingCount === 0) {
      record('Device Group Batch Deletion', 'DELETE /api/v1/admin/devicegroup', 'DB device_groups row removal', 'PASS', `All ${createdDeviceGroupIDs.length} test device groups successfully purged`);
      createdDeviceGroupIDs.length = 0; // Cleared
    } else {
      record('Device Group Batch Deletion', 'DELETE /api/v1/admin/devicegroup', 'DB device_groups row removal', 'FAIL', `Remaining test groups in DB: ${remainingCount}`);
      throw new Error('Device group batch deletion failed');
    }

    // --- 13. Testing Admin Device Groups UI Rendering via Puppeteer ---
    console.log('\n--- 13. Testing Admin Device Groups UI Rendering via Puppeteer ---');
    const browser = await puppeteer.launch({
      headless: 'new',
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });
    const page = await browser.newPage();
    await page.setViewport({ width: 1600, height: 1000 });

    await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
    await page.waitForSelector('input#username');
    await page.type('input#username', 'admin');
    await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
    await page.click('button[type="submit"]');
    await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
    await sleep(1000);

    // Navigate to /#/admin/device_group
    await page.goto(`${BASE_URL}/#/admin/device_group`, { waitUntil: 'networkidle2' });
    await sleep(2000);

    const uiCheck = await page.evaluate(() => {
      const text = document.body.innerText;
      const hasTitle = text.includes('设备组管理') || text.includes('站点管理员');
      const hasAddBtn = Array.from(document.querySelectorAll('button')).some(b => b.innerText && b.innerText.includes('添加设备组'));
      const hasClearBtn = Array.from(document.querySelectorAll('button')).some(b => b.innerText && b.innerText.includes('清空流量'));
      const hasTable = !!document.querySelector('.ant-table');
      return { hasTitle, hasAddBtn, hasClearBtn, hasTable };
    });

    if (uiCheck.hasTitle && uiCheck.hasAddBtn && uiCheck.hasClearBtn && uiCheck.hasTable) {
      record('Admin Device Group UI E2E', 'Web UI (/#/admin/device_group)', 'Toolbar, Table & Action Modals', 'PASS', 'Admin device groups management page rendered completely with operational toolbar and data table');
    } else {
      record('Admin Device Group UI E2E', 'Web UI (/#/admin/device_group)', 'Toolbar, Table & Action Modals', 'FAIL', `UI elements missing: ${JSON.stringify(uiCheck)}`);
      throw new Error('Admin device group UI check failed');
    }

    await browser.close();

  } finally {
    // Cleanup any lingering rules
    for (const rId of createdRuleIDs) {
      await fetch(`${BASE_URL}/api/v1/user/forward/${rId}`, {
        method: 'DELETE',
        headers: { 'Authorization': authTestUser }
      }).catch(() => {});
    }

    // Cleanup any lingering device groups
    if (createdDeviceGroupIDs.length > 0) {
      const idsStr = createdDeviceGroupIDs.join(',');
      console.log(`Cleaning up lingering test device groups: ${idsStr}...`);
      await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM device_groups WHERE id IN (${idsStr})'); c.execute('DELETE FROM device_group_folder_rels WHERE dg_id IN (${idsStr})'); c.commit()"`);
    }

    // Cleanup lingering folder
    if (testFolderID) {
      await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM device_group_folders WHERE id=${testFolderID}'); c.execute('DELETE FROM device_group_folder_rels WHERE folder_id=${testFolderID}'); c.commit()"`);
    }

    // Cleanup test user
    console.log(`Cleaning up test user #${testUid}...`);
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM forward_rules WHERE uid=${testUid}'); c.execute('DELETE FROM users WHERE id=${testUid}'); c.commit()"`);
  }

  console.log('\n>>> STATION 15 ALL TESTS PASSED! <<<');
  return { station: 'Station 15: Admin Device Groups', passed: true, results };
}

if (require.main === module) {
  runStation15Test().catch(err => {
    console.error('STATION 15 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation15Test };
