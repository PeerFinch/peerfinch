// Compile the existing PeerFinch vector into the PNG sizes used by Windows.
import { chromium } from 'playwright-core';
import { chrome } from '../../tests/fixture.mjs';
import { resolve, join } from 'node:path';
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { createHash } from 'node:crypto';

const svg = readFileSync('public/finch.svg');
if (createHash('sha256').update(svg).digest('hex') !== '5df9dea95d357e7125f78f4f70be3c034d12de647f16f76ede33e97a15b3514f') {
  throw new Error('Review changed artwork before building');
}
const output = resolve(process.argv[2]);
mkdirSync(output, { recursive: true });
const browser = await chromium.launch({ executablePath: chrome() });
try {
  const ctx = await browser.newContext({ offline: true });
  const page = await ctx.newPage();
  const source = 'data:image/svg+xml;base64,' + svg.toString('base64');
  for (const [file, size] of [['Square44x44Logo',44], ['StoreLogo',50], ['Square150x150Logo',150]]) {
    const data = await page.evaluate(async ({ source, size }) => {
      const img = new Image();
      img.src = source;
      await img.decode();
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = size;
      const width = Math.round(size * 0.92);
      const height = width * img.height / img.width;
      canvas.getContext('2d').drawImage(img,(size-width)/2,(size-height)/2,width,height);
      return canvas.toDataURL('image/png').split(',')[1];
    }, { source, size });
    const bytes = Buffer.from(data, 'base64');
    if (bytes.readUInt32BE(16) !== size || bytes.readUInt32BE(20) !== size) throw new Error('Unexpected dimensions');
    writeFileSync(join(output, file + '.png'), bytes);
  }
} finally {
  await browser.close();
}
