import assert from 'node:assert/strict';
import test from 'node:test';
import { sealAttachment } from '../src/attachments.ts';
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
  const readParts = async (_size: number, get: (index: number) => Promise<Response>) => (await get(0)).blob();
  assert.doesNotMatch(JSON.stringify(sealed), /Private title|shared text/);
  const shared = await openShare(fragment, request, readParts);
  assert.equal(shared.title, 'Private title');
  assert.equal(await (await shared.load()).text(), 'shared text');

  const other = await sealShare({ ...entry, id: crypto.randomUUID() });
  assert.notEqual(other.proof, proof);
  await assert.rejects(openShare(fragment, async () => Response.json({ ...sealed, expires: Date.now() - 1 }), readParts), /expired/);
  await assert.rejects(openShare(fragment.replace('1d.', '7d.'), async () => Response.json({
    ...sealed, expires: Date.now() + 10000,
  }), readParts));
});
