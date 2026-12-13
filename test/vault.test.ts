import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  createSalt, createVaultSecret, deriveVaultKey, importVaultSecret,
  InvalidCredentials, openVault, sealVault,
} from '../src/crypto.ts';
import { encryptedSize, openAttachment, sealAttachment } from '../src/attachments.ts';

test('the content key opens only its own salt and revision', async () => {
  const secret = await importVaultSecret(createVaultSecret());
  const salt = createSalt();
  const key = await deriveVaultKey(secret, salt);
  const items = [{ title: '<private name>', text: ' private text\n', data: 'AAECAw==' }];
  const payload = await sealVault(items, key, salt, 1);
  assert.deepEqual(await openVault({ payload, revision: 1 }, key), items);
  assert.doesNotMatch(JSON.stringify(payload), /private name|private text|AAECAw/);
  assert.notEqual((await sealVault(items, key, salt, 1)).iv, payload.iv);

  const wrongSecret = await importVaultSecret(createVaultSecret());
  const wrongKey = await deriveVaultKey(wrongSecret, salt);
  await assert.rejects(openVault({ payload, revision: 1 }, wrongKey), InvalidCredentials);
  const wrongSalt = await deriveVaultKey(secret, createSalt());
  await assert.rejects(openVault({ payload, revision: 1 }, wrongSalt), InvalidCredentials);
  await assert.rejects(openVault({ payload, revision: 2 }, key), InvalidCredentials);
});

test('attachments use independent authenticated chunks and reject changed IDs or incomplete downloads', async () => {
  const id = 'test-id';
  const plaintext = new Blob([new Uint8Array(4 * 1024 * 1024).fill(10), 'last chunk']);
  const { key, blob } = await sealAttachment(plaintext, id);
  const descriptor = { id, size: plaintext.size, assetKey: key };
  assert.equal(blob.size, encryptedSize(plaintext.size));
  assert.equal(blob.size, plaintext.size + 32);
  assert.deepEqual(await (await openAttachment(blob, descriptor)).arrayBuffer(), await plaintext.arrayBuffer());
  await assert.rejects(openAttachment(blob, { ...descriptor, id: 'different-id' }));
  await assert.rejects(openAttachment(blob.slice(0, -1), descriptor), /incomplete/);
  const empty = await sealAttachment(new Blob(), id);
  assert.equal((await openAttachment(empty.blob, { id, size: 0, assetKey: empty.key })).size, 0);
});
