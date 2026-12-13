import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdtemp, readFile, realpath, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';

test('the Worker reads billing, preserves extended shares, and retains successful unlocks', async (t) => {
  const wrangler = await realpath(process.env.CLIPBOARD_WRANGLER);
  const { Miniflare, convertV4MiniflareOptions } = createRequire(wrangler)('miniflare');
  const directory = await mkdtemp(join(tmpdir(), 'clipboard-worker-test-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  execFileSync(process.execPath, [wrangler, 'deploy', '--dry-run', '--outdir', directory], {
    env: { ...process.env, WRANGLER_SEND_METRICS: 'false', WRANGLER_HIDE_BANNER: 'true' },
  });
  const operatorKey = 'ab'.repeat(32);
  const billingAccount = '12'.repeat(16);
  const billingPath = `https://api.cloudflare.com/client/v4/accounts/${billingAccount}/billable-usage`;
  let billingResponse = () => Response.json({ success: true, result: [{
    ServiceName: 'R2 Storage',
    ChargeDescription: 'Standard Storage',
    ConsumedQuantity: 1,
    ConsumedUnit: 'GB-months',
    BillingPeriodStart: '2026-12-01T00:00:00Z',
    ChargePeriodEnd: '2026-12-12T00:00:00Z',
    BilledCost: 0,
    BillingCurrency: 'USD',
  }] });
  let billingRequests = 0;
  const runtime = new Miniflare(convertV4MiniflareOptions({
    unsafeTriggerHandlers: true,
    workers: [{
      modules: [{ type: 'ESModule', path: 'index.js', contents: await readFile(join(directory, 'index.js'), 'utf8') }],
      compatibilityDate: '2026-12-11',
      durableObjects: { PIN_GATE: { className: 'PINGate', useSQLite: true } },
      r2Buckets: ['BUCKET'],
      outboundService(request) {
        billingRequests++;
        assert.equal(request.url, billingPath);
        assert.equal(request.headers.get('Authorization'), 'Bearer test-billing-token');
        return billingResponse();
      },
      bindings: {
        CLIPBOARD_MASTER_KEY: 'cd'.repeat(32),
        CLIPBOARD_INITIAL_PIN: '123456',
        CLIPBOARD_RECOVERY_KEY: operatorKey,
        CF_BILLING_ACCOUNT_ID: billingAccount,
        CF_BILLING_API_TOKEN: 'test-billing-token',
      },
    }],
  }));
  t.after(() => runtime.dispose());
  const request = (path, options) => runtime.dispatchFetch(`http://localhost${path}`, options);
  const json = (method, data, headers = {}) => ({ method, body: JSON.stringify(data), headers });
  const unlock = await request('/api/unlock', json('POST', { pin: '123456' }));
  assert.equal(unlock.status, 200);
  const { token } = await unlock.json();
  const auth = { Authorization: `Bearer ${token}` };
  const billing = async () => (await request('/api/storage-status?summary=1', { headers: auth })).json();
  const status = await billing();
  assert.equal(status.kind, 'allowance', JSON.stringify(status));
  assert.equal(status.remainingGBMonths, 9);
  assert.equal(status.charges.amount, 0);
  billingResponse = () => Response.redirect('https://example.com/billing', 302);
  assert.equal((await billing()).billing, 'unavailable');
  assert.equal(billingRequests, 2);
  const bucket = await runtime.getR2Bucket('BUCKET');
  const gone = `7d/${crypto.randomUUID()}`;
  const kept = `7d/${crypto.randomUUID()}`;
  const shortened = `never/${crypto.randomUUID()}`;
  const now = Date.now();
  const proof = '12'.repeat(32);
  for (const [key, expiry] of [[gone, now - 1], [kept, now + 60_000], [shortened, 0]]) {
    await bucket.put(`uploads/${key}/0`, 'part zero', { customMetadata: { expires: String(expiry) } });
    await bucket.put(`uploads/${key}/1`, 'part one', { customMetadata: { expires: String(expiry) } });
    await bucket.put(`uploads/${key}/share.json`, JSON.stringify({ iv: 'iv', ciphertext: 'data' }), {
      customMetadata: { expires: String(expiry), proofHash: createHash('sha256').update(proof).digest('hex') },
    });
  }
  const shareAuth = { Authorization: `Share ${proof}` };
  const share = path => request(`/api/share/${path}`, { headers: shareAuth });
  const edit = await request(`/api/items/${kept}/expiry`, json('PUT', { tier: 'never' }, auth));
  assert.deepEqual(await edit.json(), { tier: 'never', expires: 0 });
  const namespace = await runtime.getDurableObjectNamespace('PIN_GATE');
  const expiries = namespace.get(namespace.idFromName('item-expiries'));
  assert.equal(await expiries.setItemExpiry(shortened, 0, { tier: '1d', expires: now - 1 }), true);
  // Give the scan an original deadline that has passed since the owner extended it.
  await bucket.put(`uploads/${kept}/0`, 'part zero', { customMetadata: { expires: String(now - 1) } });
  const sweep = await request('/cdn-cgi/local/scheduled?cron=*/5+*+*+*+*');
  assert.equal(sweep.status, 200, await sweep.text());
  assert.equal(await bucket.head(`uploads/${gone}/0`), null);
  assert.equal(await bucket.head(`uploads/${gone}/1`), null);
  assert.equal(await bucket.head(`uploads/${gone}/share.json`), null);
  assert.equal(await bucket.head(`uploads/${shortened}/0`), null);
  assert.equal((await share(gone)).status, 404);
  assert.equal((await share(shortened)).status, 404);
  assert.equal((await request(`/api/items/${gone}/expiry`, json('PUT', { tier: 'never' }, auth))).status, 404);
  assert.equal((await (await share(kept)).json()).expires, 0);
  assert.equal(await (await share(`${kept}/1`)).text(), 'part one');
  const purged = await request('/api/vault', json('POST', [gone, kept, shortened], auth));
  assert.deepEqual(await purged.json(), [gone, shortened]);
  await bucket.put('vault/index.json', JSON.stringify({ revision: 1, payload: {} }));
  const vault = await (await request('/api/vault', { headers: auth })).json();
  assert.equal(vault.expiries[shortened].expires, now - 1);
  assert.equal(vault.expiries[kept].expires, 0);
  assert.equal((await request(`/api/items/${kept}`, { method: 'DELETE', headers: auth })).status, 204);
  assert.equal((await share(kept)).status, 404);

  assert.equal((await request('/api/recovery', { method: 'POST', headers: auth })).status, 401);
  assert.equal((await request('/api/recovery', {
    method: 'POST', headers: { Authorization: `Bearer ${operatorKey}`, 'CF-Connecting-IP': '192.0.2.1' },
  })).status, 204);

  const history = namespace.get(namespace.idFromName('activity:logins'));
  const visit = { time: Date.now(), ip: '192.0.2.1', browser: '', location: '' };
  await history.appendActivity({ ...visit, outcome: 'success' });
  for (let index = 0; index < 202; index++) {
    await history.appendActivity({ ...visit, time: visit.time + index, outcome: 'invalid' });
  }
  const blocked = { ...visit, time: visit.time + 202, outcome: 'locked' };
  await history.appendActivity(blocked);
  await history.appendActivity(blocked);
  const events = await history.listActivity();
  assert.ok(events.some(event => event.outcome === 'success'));
  assert.equal(events.find(event => event.outcome === 'locked').repeats, 2);
});
