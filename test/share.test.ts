import assert from 'node:assert/strict';
import test from 'node:test';
import { compressedBlob, prepareAttachment } from '../src/attachments.ts';
import { openShare, sealShare, type ShareItem } from '../src/share.ts';

test('a share unlocks just its item and refuses expired metadata', async () => {
  const id = crypto.randomUUID();
  const blob = new Blob(['shared text']);
  const { key, parts } = await prepareAttachment(blob, id);
  const { value: part } = await parts.next();
  assert.ok(part);
  const entry: ShareItem = { id, type: 'text', title: 'Private title', tier: '1d', size: blob.size, assetKey: key };
  const { sealed, proof } = await sealShare(entry);
  const path = `/share/1d/${id}`;
  const request = async (url: string, suppliedProof: string) => {
    assert.equal(suppliedProof, proof);
    if (url === path) return Response.json({ ...sealed, expires: Date.now() + 10000 });
    assert.equal(url, `${path}/0`);
    return new Response(part);
  };
  assert.doesNotMatch(JSON.stringify(sealed), /Private title|shared text/);
  const shared = await openShare(entry, request);
  assert.equal(JSON.parse(shared.metadata).title, 'Private title');
  assert.equal(await (await shared.load(blob.size)).text(), 'shared text');

  const other = await sealShare({ ...entry, id: crypto.randomUUID() });
  assert.notEqual(other.proof, proof);
  await assert.rejects(openShare(entry, async () => Response.json({ ...sealed, expires: Date.now() - 1 })), /expired/);
  await assert.rejects(openShare({ ...entry, tier: '7d' }, async () => Response.json({
    ...sealed, expires: Date.now() + 10000,
  })));
});

test('compressed shares carry metadata and restore the original bytes', async () => {
  const id = crypto.randomUUID();
  const original = new Blob(['lossless share\n'.repeat(1000)]);
  const compressed = await compressedBlob(original, () => {});
  const { key, parts } = await prepareAttachment(compressed, id);
  const { value: part } = await parts.next();
  assert.ok(part);
  const entry: ShareItem = {
    id, tier: 'never', type: 'file', title: 'Compressed',
    size: compressed.size, originalSize: original.size, assetKey: key,
  };
  const { sealed } = await sealShare(entry);
  const request = async (path: string) => path.endsWith('/0')
    ? new Response(part)
    : Response.json({ ...sealed, expires: 0 });
  const shared = await openShare(entry, request);
  assert.equal(JSON.parse(shared.metadata).originalSize, original.size);
  assert.equal(await (await shared.load(compressed.size, original.size)).text(), await original.text());
});

test('one share identity works with metadata updated between Never and a deadline', async () => {
  const id = crypto.randomUUID();
  const blob = new Blob(['same item']);
  const { key, parts } = await prepareAttachment(blob, id);
  const { value: part } = await parts.next();
  assert.ok(part);
  const deadline = Date.now() + 60_000;
  for (const tier of ['never', '7d'] as const) {
    const entry: ShareItem = {
      id, tier, size: blob.size, title: 'Same link', type: 'text', assetKey: key,
    };
    const { sealed, proof } = await sealShare(entry);
    for (const expires of [0, deadline]) {
      const share = await openShare(entry, async (path, suppliedProof) => {
        assert.equal(suppliedProof, proof);
        return path.endsWith('/0') ? new Response(part) : Response.json({ ...sealed, expires });
      });
      assert.equal(share.expires, expires);
      assert.equal(await (await share.load(blob.size)).text(), 'same item');
    }
  }
});
