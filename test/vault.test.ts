import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { test } from 'node:test';
import {
  createSalt, deriveVaultKey, importVaultSecret,
  InvalidCredentials, openVault, sealVault,
} from '../src/crypto.ts';
import { compressedBlob, encryptedSize, prepareAttachment, readAttachment } from '../src/attachments.ts';
import { MAX_ATTACHMENT_BYTES, MAX_ENCRYPTED_ATTACHMENT_BYTES, MAX_PART, MAX_READ_ATTACHMENT_BYTES, PART_BYTES } from '../src/transfer.ts';

test('the content key opens only its own salt and revision', async () => {
  const secret = await importVaultSecret(`clip1_${randomBytes(32).toString('base64url')}`);
  const salt = createSalt();
  const key = await deriveVaultKey(secret, salt);
  const items = [{ title: '<private name>', text: ' private text\n', data: 'AAECAw==' }];
  const payload = await sealVault(items, key, salt, 1);
  assert.deepEqual(await openVault({ payload, revision: 1 }, key), items);
  assert.doesNotMatch(JSON.stringify(payload), /private name|private text|AAECAw/);
  assert.notEqual((await sealVault(items, key, salt, 1)).iv, payload.iv);

  const wrongSecret = await importVaultSecret(`clip1_${randomBytes(32).toString('base64url')}`);
  const wrongKey = await deriveVaultKey(wrongSecret, salt);
  await assert.rejects(openVault({ payload, revision: 1 }, wrongKey), InvalidCredentials);
  const wrongSalt = await deriveVaultKey(secret, createSalt());
  await assert.rejects(openVault({ payload, revision: 1 }, wrongSalt), InvalidCredentials);
  await assert.rejects(openVault({ payload, revision: 2 }, key), InvalidCredentials);
});

test('attachments use independent authenticated chunks and reject changed IDs or incomplete downloads', async () => {
  const id = 'test-id';
  const plaintext = new Blob([new Uint8Array(4 * 1024 * 1024).fill(10), 'last chunk']);
  const { key, parts } = await prepareAttachment(plaintext, id);
  const { value: blob } = await parts.next();
  assert.ok(blob);
  const descriptor = { id, size: plaintext.size, assetKey: key };
  assert.equal(blob.size, encryptedSize(plaintext.size));
  assert.equal(blob.size, plaintext.size + 32);
  const get = async () => new Response(blob);
  assert.deepEqual(await (await readAttachment(descriptor, get)).arrayBuffer(), await plaintext.arrayBuffer());
  await assert.rejects(readAttachment({ ...descriptor, id: 'different-id' }, get));
  await assert.rejects(readAttachment(descriptor, async () => new Response(blob.slice(0, -1))), /incomplete/);
  const empty = await prepareAttachment(new Blob(), id);
  const { value: emptyPart } = await empty.parts.next();
  assert.ok(emptyPart);
  const opened = await readAttachment({ id, size: 0, assetKey: empty.key }, async () => new Response(emptyPart));
  assert.equal(opened.size, 0);
});

test('transport splits encrypted data and caps new uploads without rejecting legacy sizes', async () => {
  const id = 'multipart-test';
  const plaintext = new Blob([new Uint8Array(PART_BYTES).fill(5), 'tail']);
  const prepared = await prepareAttachment(plaintext, id);
  const parts: Blob[] = [];
  for await (const part of prepared.parts) parts.push(part);
  assert.deepEqual(parts.map(part => part.size), [PART_BYTES, 84]);
  const descriptor = { id, size: plaintext.size, assetKey: prepared.key };
  const opened = await readAttachment(descriptor, async index => new Response(parts[index]));
  assert.deepEqual(await opened.arrayBuffer(), await plaintext.arrayBuffer());
  await assert.rejects(readAttachment(descriptor, async index => new Response(parts[index].slice(1))), /incomplete/);
  assert.equal(MAX_ATTACHMENT_BYTES, 256 * 1024 * 1024);
  assert.equal(encryptedSize(MAX_ATTACHMENT_BYTES), MAX_ENCRYPTED_ATTACHMENT_BYTES);
  await assert.rejects(prepareAttachment({ size: MAX_ATTACHMENT_BYTES + 1 } as Blob, id), /256 MiB/);
  assert.equal(Math.ceil(encryptedSize(MAX_READ_ATTACHMENT_BYTES) / PART_BYTES) - 1, MAX_PART);
  assert.throws(() => encryptedSize(MAX_READ_ATTACHMENT_BYTES + 1), /Invalid attachment size/);
});

test('optional compression preserves original bytes and discards results that do not save space', async () => {
  const original = new Blob(['keep every byte\n'.repeat(1000)]);
  const compressed = await compressedBlob(original, () => {});
  assert.ok(compressed.size < original.size);
  const id = 'compressed-test';
  const { key, parts } = await prepareAttachment(compressed, id);
  const { value: blob } = await parts.next();
  assert.ok(blob);
  const descriptor = { id, size: compressed.size, assetKey: key, originalSize: original.size };
  const get = async () => new Response(blob);
  const opened = await readAttachment(descriptor, get);
  assert.equal(await opened.text(), await original.text());
  await assert.rejects(readAttachment({ ...descriptor, originalSize: original.size - 1 }, get), /compressed attachment size/);
  const tiny = new Blob(['a']);
  assert.equal(await compressedBlob(tiny, () => {}), tiny);
});
