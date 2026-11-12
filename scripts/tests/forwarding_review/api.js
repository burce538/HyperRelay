const fs = require('fs');
const path = require('path');
const { root, hosts } = require('./infra');
const base = 'http://' + hosts.master + ':18888/api/v1';

async function request(token, method, route, body) {
  const response = await fetch(base + route, {
    method, signal: AbortSignal.timeout(15000), headers: { Authorization: token, 'Content-Type': 'application/json' },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const result = await response.json();
  if (!response.ok || result.code !== 0) throw new Error(method + ' ' + route + ': ' + result.code + ' ' + result.msg);
  return result.data;
}
async function login() {
  const doc = fs.readFileSync(path.join(root, 'docs/TEST_ENVIRONMENT_INFRASTRUCTURE.md'), 'utf8');
  const username = process.env.NYANPASS_REVIEW_ADMIN_USERNAME || doc.match(/超级管理员用户名：`([^`]+)`/)[1];
  const password = process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || doc.match(/超级管理员密码：`([^`]+)`/)[1];
  if (password.startsWith('<')) throw new Error('Set NYANPASS_REVIEW_ADMIN_PASSWORD for the test environment');
  return request('', 'POST', '/auth/login', { username, password });
}
module.exports = { request, login };
