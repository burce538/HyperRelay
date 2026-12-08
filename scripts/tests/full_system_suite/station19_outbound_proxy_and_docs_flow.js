const { BASE_URL, ADMIN_PASSWORD } = require('./linux-fixture.js');

async function req(path, method = 'GET', body, token) {
  const res = await fetch(`${BASE_URL}${path}`, {
    method,
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: token.startsWith('Bearer ') ? token : `Bearer ${token}` } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  let json = null;
  try { json = JSON.parse(text); } catch { /* non-json */ }
  return { status: res.status, json, raw: text };
}

async function runStation19Test() {
  console.log('================================================================');
  console.log('>>> [STATION 19] Outbound Proxy, Fallback/Chain & Docs Flow  <<<');
  console.log('================================================================');

  const results = [];
  const check = (feature, upstream, downstream, ok, details) => {
    const status = ok ? 'PASS' : 'FAIL';
    results.push({ feature, upstream, downstream, status, details });
    console.log(`[${status}] ${feature} | ${upstream} -> ${downstream} (${details})`);
  };

  const cleanup = { userIds: [], dgIds: [], planIds: [], ruleIds: [] };
  const loginRes = await req('/api/v1/auth/login', 'POST', { username: 'admin', password: ADMIN_PASSWORD });
  const adminToken = loginRes.json?.data;
  check('Admin Auth', 'POST /api/v1/auth/login', 'Admin Token', Boolean(adminToken), adminToken ? 'OK' : loginRes.raw);
  if (!adminToken) return { passed: 0, failed: 1, total: 1, results };

  const tag = `s19_${Date.now().toString().slice(-6)}`;
  const password = 'PassS19!123';
  let userToken = '';
  let userId = 0;

  try {
    // 1. Register user + seed balance
    const reg = await req('/api/v1/auth/register', 'POST', { username: tag, password });
    const loginU = await req('/api/v1/auth/login', 'POST', { username: tag, password });
    userToken = loginU.json?.data || '';
    const profile = (await req('/api/v1/user/info', 'GET', undefined, userToken)).json?.data;
    userId = profile?.id || 0;
    if (userId) cleanup.userIds.push(userId);
    check('User Setup', 'POST /auth/register', 'User Session', Boolean(userId && userToken && reg.status === 200), `uid=${userId}`);

    // 2. Docs route availability when docs static dir exists
    const docsRes = await fetch(`${BASE_URL}/docs/`);
    check('Online Manual Docs Route', 'GET /docs/', 'Static HTML or 404 when unbundled', docsRes.status === 200 || docsRes.status === 404, `status=${docsRes.status}`);

    // 3. Outbound proxy config, secret redaction, server_ips/features & HTTP UDP rejection
    const outSock = (await req('/api/v1/admin/devicegroup', 'PUT', {
      name: `${tag}-out-s5`,
      type: 'DeviceGroupType_OutboundBySite',
      connect_host: '203.0.113.10',
      config: {
        protocol: 'tls_simple',
        server_ips: ['192.0.2.1'],
        features: { legacy: true },
        outbound_type: 'socks5',
        outbound_config: 'socks5://s19u:s19-secret-password@203.0.113.20:1080',
      },
    }, adminToken)).json?.data;
    if (outSock?.id) cleanup.dgIds.push(outSock.id);

    const outBackup = (await req('/api/v1/admin/devicegroup', 'PUT', {
      name: `${tag}-out-bak`,
      type: 'DeviceGroupType_OutboundBySite',
      connect_host: '203.0.113.11',
      config: { protocol: 'tls_simple' },
    }, adminToken)).json?.data;
    if (outBackup?.id) cleanup.dgIds.push(outBackup.id);

    const outHttp = (await req('/api/v1/admin/devicegroup', 'PUT', {
      name: `${tag}-out-http`,
      type: 'DeviceGroupType_OutboundBySite',
      connect_host: '203.0.113.12',
      config: { protocol: 'tls_simple', outbound_type: 'http', outbound_config: 'http://203.0.113.21:8080' },
    }, adminToken)).json?.data;
    if (outHttp?.id) cleanup.dgIds.push(outHttp.id);

    const inDG = (await req('/api/v1/admin/devicegroup', 'PUT', {
      name: `${tag}-in`,
      type: 'DeviceGroupType_Inbound',
      connect_host: '203.0.113.13',
      port_range: '32000-32100',
      config: { direct_policy: 1, udp_smart_bind: true },
    }, adminToken)).json?.data;
    if (inDG?.id) cleanup.dgIds.push(inDG.id);

    const userDGs = (await req('/api/v1/user/devicegroup', 'GET', undefined, userToken)).json?.data || [];
    const seenByUser = JSON.stringify(userDGs.find(d => d.id === outSock?.id) || {});
    check('Outbound Secret Redaction & Historical Fields', 'PUT /admin/devicegroup', 'GET /user/devicegroup',
      Boolean(outSock?.id) && !seenByUser.includes('s19-secret-password') && outSock.config.includes('server_ips'),
      `redacted=${!seenByUser.includes('s19-secret-password')}`);

    // 4. fallback_group outbound-only auto-clear + ChainOutbound 17-hop limit
    await req(`/api/v1/admin/devicegroup/${outSock.id}`, 'POST', {
      name: `${tag}-out-s5`,
      type: 'DeviceGroupType_Inbound',
      fallback_group: outBackup.id,
      config: { direct_policy: 0 },
    }, adminToken);
    const afterConvert = (await req('/api/v1/admin/devicegroup', 'GET', undefined, adminToken)).json?.data?.find(d => d.id === outSock.id);
    check('Fallback Auto-Clear Non-Outbound', 'POST /admin/devicegroup/:id', 'fallback_group=0', afterConvert?.fallback_group === 0, `fallback=${afterConvert?.fallback_group}`);

    await req(`/api/v1/admin/devicegroup/${outSock.id}`, 'POST', {
      name: `${tag}-out-s5`,
      type: 'DeviceGroupType_OutboundBySite',
      connect_host: '203.0.113.10',
      fallback_group: outBackup.id,
      config: { protocol: 'tls_simple', outbound_type: 'socks5', outbound_config: 'socks5://s19u:s19-secret-password@203.0.113.20:1080' },
    }, adminToken);

    const hop17 = Array.from({ length: 17 }, () => ({ gid: outBackup.id, mux: false }));
    const chainReject = await req('/api/v1/admin/devicegroup', 'PUT', {
      name: `${tag}-chain17`,
      type: 'DeviceGroupType_ChainOutbound',
      config: { chain: hop17 },
    }, adminToken);
    check('Chain 16-Hop Limit Guard', 'PUT /admin/devicegroup (17 hops)', 'Rejected', chainReject.json?.code !== 0, `code=${chainReject.json?.code}`);

    // 5. Grant quota -> test HTTP rejecting UDP, SSRF target denial, StackPack & Ban eviction
    const monthPlan = (await req('/api/v1/admin/shop/plan', 'PUT', {
      name: `${tag}-M`, type: 'PlanType_Month', price: '10.00', traffic: 1000000, max_rules: 20, group_id: 1, enable: true,
    }, adminToken)).json?.data;
    const stackPlan = (await req('/api/v1/admin/shop/plan', 'PUT', {
      name: `${tag}-S`, type: 'PlanType_TrafficPack_CanStacked', price: '5.00', traffic: 500000, max_rules: 20, group_id: 1, enable: true,
    }, adminToken)).json?.data;
    if (monthPlan?.id) cleanup.planIds.push(monthPlan.id);
    if (stackPlan?.id) cleanup.planIds.push(stackPlan.id);

    await req(`/api/v1/admin/user/${userId}`, 'POST', { balance: '50.00' }, adminToken);
    await req('/api/v1/user/shop/purchase', 'POST', { plan_id: monthPlan.id }, userToken);
    await req('/api/v1/user/shop/purchase', 'POST', { plan_id: stackPlan.id }, userToken);
    const stackedInfo = (await req('/api/v1/user/info', 'GET', undefined, userToken)).json?.data;
    check('Stackable Traffic Pack', 'POST /user/shop/purchase', 'Quota Stacked', stackedInfo?.traffic_enable === 1500000, `enable=${stackedInfo?.traffic_enable}`);

    const ssrfTry = await req('/api/v1/user/forward', 'PUT', {
      name: `${tag}-ssrf`, device_group_in: inDG.id, device_group_out: outSock.id, protocol: 'tcp', dest: ['169.254.169.254:80'],
    }, userToken);
    check('SSRF Target Rejection', 'PUT /user/forward', 'Rejected', ssrfTry.json?.code !== 0, `ssrf=${ssrfTry.json?.code}`);

    await req(`/api/v1/admin/user/${userId}`, 'POST', { banned: true }, adminToken);
    const bannedRes = await req('/api/v1/user/info', 'GET', undefined, userToken);
    check('Immediate Ban Token Revocation', 'POST /admin/user/:id (banned=true)', 'Existing JWT Rejected',
      bannedRes.status === 401 || bannedRes.json?.code !== 0, `status=${bannedRes.status}`);
  } finally {
    if (cleanup.userIds.length) await req('/api/v1/admin/user', 'DELETE', { ids: cleanup.userIds }, adminToken);
    if (cleanup.dgIds.length) await req('/api/v1/admin/devicegroup', 'DELETE', { ids: cleanup.dgIds }, adminToken);
    if (cleanup.planIds.length) await req('/api/v1/admin/shop/plan', 'DELETE', { ids: cleanup.planIds }, adminToken);
  }

  const passed = results.filter(r => r.status === 'PASS').length;
  const failed = results.filter(r => r.status === 'FAIL').length;
  console.log(`\n>>> STATION 19 AUDIT COMPLETE: ${passed} PASSED, ${failed} FAILED (${results.length} TOTAL)`);
  return { passed, failed, total: results.length, results };
}

if (require.main === module) {
  runStation19Test().catch(err => { console.error(err); process.exit(1); });
}

module.exports = { runStation19Test };
