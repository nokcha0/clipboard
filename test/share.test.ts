import assert from 'node:assert/strict';
import test from 'node:test';
import { compressedBlob, sealAttachment } from '../src/attachments.ts';
import { openShare, sealShare, type ShareItem } from '../src/share.ts';

test('a share unlocks just its item and refuses expired metadata', async () => {
  const id = crypto.randomUUID();
  const blob = new Blob(['shared text']);
  const attachment = await sealAttachment(blob, id);
  const entry: ShareItem = { id, type: 'text', title: 'Private title', tier: '1d', size: blob.size, assetKey: attachment.key };
  const { sealed, proof } = await sealShare(entry);
  const fragment = `#1d.${id}.${attachment.key.replaceAll('+', '-').replaceAll('/', '_').slice(0, -1)}`;
  const path = `/share/1d/${id}`;
  const request = async (url: string, suppliedProof: string) => {
    assert.equal(suppliedProof, proof);
    if (url === path) return Response.json({ ...sealed, expires: Date.now() + 10000 });
    assert.equal(url, `${path}/0`);
    return new Response(attachment.blob);
  };
  assert.doesNotMatch(JSON.stringify(sealed), /Private title|shared text/);
  const shared = await openShare(fragment, request);
  assert.equal(shared.title, 'Private title');
  assert.equal(await (await shared.load()).text(), 'shared text');

  const other = await sealShare({ ...entry, id: crypto.randomUUID() });
  assert.notEqual(other.proof, proof);
  await assert.rejects(openShare(fragment, async () => Response.json({ ...sealed, expires: Date.now() - 1 })), /expired/);
  await assert.rejects(openShare(fragment.replace('1d.', '7d.'), async () => Response.json({
    ...sealed, expires: Date.now() + 10000,
  })));
});

test('compressed shares expose the original size and reject invalid metadata before downloading', async () => {
  const id = crypto.randomUUID();
  const original = new Blob(['lossless share\n'.repeat(1000)]);
  const compressed = await compressedBlob(original, () => {});
  const attachment = await sealAttachment(compressed, id);
  const entry: ShareItem = {
    id, tier: 'never', type: 'file', title: 'Compressed',
    size: compressed.size, originalSize: original.size, assetKey: attachment.key,
  };
  const hash = `#never.${id}.${attachment.key.replaceAll('+', '-').replaceAll('/', '_').slice(0, -1)}`;
  const { sealed } = await sealShare(entry);
  const request = async (path: string) => path.endsWith('/0')
    ? new Response(attachment.blob)
    : Response.json({ ...sealed, expires: 0 });
  const shared = await openShare(hash, request);
  assert.equal(shared.size, original.size);
  assert.equal(await (await shared.load()).text(), await original.text());
  const invalid = await sealShare({ ...entry, originalSize: compressed.size });
  await assert.rejects(openShare(hash, async () => Response.json({ ...invalid.sealed, expires: 0 })), /compressed attachment size/);
});

test('one share fragment works after expiry changes between Never and a deadline', async () => {
  const id = crypto.randomUUID();
  const blob = new Blob(['same item']);
  const attachment = await sealAttachment(blob, id);
  const deadline = Date.now() + 60_000;
  for (const tier of ['never', '7d'] as const) {
    const { sealed, proof } = await sealShare({
      id, tier, size: blob.size, title: 'Same link', type: 'text', assetKey: attachment.key,
    });
    const hash = `#${tier}.${id}.${attachment.key.replaceAll('+', '-').replaceAll('/', '_').slice(0, -1)}`;
    for (const expires of [0, deadline]) {
      const share = await openShare(hash, async (path, suppliedProof) => {
        assert.equal(suppliedProof, proof);
        return path.endsWith('/0') ? new Response(attachment.blob) : Response.json({ ...sealed, expires });
      });
      assert.equal(share.expires, expires);
      assert.equal(await (await share.load()).text(), 'same item');
    }
  }
});
