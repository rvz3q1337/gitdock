const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { execSync } = require('child_process');
const asar = require('@electron/asar');

const RESOURCES_DIR = path.join(process.env.LOCALAPPDATA, 'gitkraken', 'app-12.7.0', 'resources');
const ASAR_PATH = path.join(RESOURCES_DIR, 'app.asar');
const BACKUP_PATH = path.join(RESOURCES_DIR, 'app.asar.bak');

function padExact(replacement, targetLen) {
  if (replacement.length > targetLen) {
    throw new Error(`Replacement too long (${replacement.length} > ${targetLen}): ${replacement}`);
  }
  return replacement + ' '.repeat(targetLen - replacement.length);
}

function replaceExactOnce(src, regex, makeReplacement, label) {
  const matches = [...src.matchAll(regex)];
  if (matches.length !== 1) {
    throw new Error(`Expected 1 match for ${label}, got ${matches.length}`);
  }
  const m = matches[0];
  const full = m[0];
  const rep = makeReplacement(m);
  const padded = padExact(rep, full.length);
  const idx = m.index;
  return src.slice(0, idx) + padded + src.slice(idx + full.length);
}

function patchCoreBundle(sourceAsar, relPath, isMain) {
  const buf = asar.extractFile(sourceAsar, relPath);
  let src = buf.toString('utf8');
  const origByteLen = buf.length;

  // 1. Force getLicensedFeatures selector to return ["pro", "advanced"]
  src = replaceExactOnce(
    src,
    /(getLicensedFeatures=\(0,[$\w]+\.createSelector\)\(getAppSettings,)\(\(\{licensedFeatures:[$\w]+\}\)=>[$\w]+\)(\))/g,
    (m) => `${m[1]}(()=>["pro","advanced"])${m[2]}`,
    `${relPath}::getLicensedFeatures`
  );

  // 2. Force getIsPro selector to return !0 (avoid being shadowed by isAdvancedLicensed)
  src = replaceExactOnce(
    src,
    /(getIsPro=\(0,[$\w]+\.createSelector\)\([^()]+,)\(\([$\w,]+\)=>!\(![$\w]+&&![$\w]+\)\|\|![$\w]+&&[$\w]+\.some\(\([$\w]+=>[$\w]+===[$\w]+\.licensedFeatures\.pro\)\)\)(\))/g,
    (m) => `${m[1]}(()=>!0)${m[2]}`,
    `${relPath}::getIsPro`
  );

  // 3. Kill analytics & bug reporting selectors
  src = replaceExactOnce(
    src,
    /(getOptIntoAnalytics=\(0,[$\w]+\.createSelector\)\(getIsNormalClient,getAppSettings,)\(\([$\w]+,[$\w]+\)=>[$\w]+&&[$\w]+\.optIntoAnalytics\)(\))/g,
    (m) => `${m[1]}(()=>!1)${m[2]}`,
    `${relPath}::getOptIntoAnalytics`
  );

  src = replaceExactOnce(
    src,
    /(getOptIntoBugReporting=\(0,[$\w]+\.createSelector\)\(getIsNormalClient,getAppSettings,)\(\([$\w]+,[$\w]+\)=>[$\w]+&&[$\w]+\.optIntoBugReporting\)(\))/g,
    (m) => `${m[1]}(()=>!1)${m[2]}`,
    `${relPath}::getOptIntoBugReporting`
  );

  // 4. Main-only: phone-home feature check + OTel hard-disable
  if (isMain) {
    src = replaceExactOnce(
      src,
      /doesHaveFeature=([$\w]+)=>[$\w]+\.default\.includes\(\1,[$\w]+\)/g,
      (m) => `doesHaveFeature=${m[1]}=>${m[1]}=="pro"||${m[1]}=="advanced"`,
      `${relPath}::doesHaveFeature`
    );

    src = replaceExactOnce(
      src,
      /(se\.initializeTelemetry=function\([$\w=,!]+\)\{)if\([$\w]+\)return;/g,
      (m) => `${m[1]}return;`,
      `${relPath}::initializeTelemetry`
    );
  }

  const outBuf = Buffer.from(src, 'utf8');
  if (outBuf.length !== origByteLen) {
    throw new Error(`Byte length mismatch for ${relPath}: ${outBuf.length} !== ${origByteLen}`);
  }

  new vm.Script(src, { filename: relPath });
  return outBuf;
}

function patchUpdaterChunk(sourceAsar, relPath) {
  const buf = asar.extractFile(sourceAsar, relPath);
  let src = buf.toString('utf8');
  const origByteLen = buf.length;

  src = replaceExactOnce(
    src,
    /AutoUpdaterWin32\.prototype\.supportsUpdates=function\(\)\{return [$\w]+\.existsSync\(\)\}/g,
    () => `AutoUpdaterWin32.prototype.supportsUpdates=function(){return!1}`,
    `${relPath}::supportsUpdates`
  );

  src = replaceExactOnce(
    src,
    /AutoUpdaterWin32\.prototype\.checkForUpdates=function\(\)\{if\(!this\.updateUrl\)throw new Error\("Update url is not set"\);this\.emit\("checking-for-update"\),[$\w]+\.existsSync\(\)\?this\.downloadUpdate\(\(\([$\w,]+\)=>\{[\s\S]+?\}\)\):this\.emit\("update-not-available"\)\}/g,
    () => `AutoUpdaterWin32.prototype.checkForUpdates=function(){this.emit("update-not-available")}`,
    `${relPath}::checkForUpdates`
  );

  const outBuf = Buffer.from(src, 'utf8');
  if (outBuf.length !== origByteLen) {
    throw new Error(`Byte length mismatch for ${relPath}: ${outBuf.length} !== ${origByteLen}`);
  }

  new vm.Script(src, { filename: relPath });
  return outBuf;
}

function getMeta(header, relPath) {
  const parts = relPath.split('\\');
  let node = header;
  for (const p of parts) {
    if (!node.files || !node.files[p]) {
      throw new Error(`ASAR path not found in header: ${relPath}`);
    }
    node = node.files[p];
  }
  return node;
}

function main() {
  try {
    const out = execSync('tasklist /FI "IMAGENAME eq gitkraken.exe" /NH', { encoding: 'utf8' });
    if (out.toLowerCase().includes('gitkraken.exe')) {
      console.error('ERROR: Close GitKraken before patching.');
      process.exit(1);
    }
  } catch (_) {}

  if (!fs.existsSync(ASAR_PATH)) {
    console.error('ERROR: app.asar not found at', ASAR_PATH);
    process.exit(1);
  }

  if (!fs.existsSync(BACKUP_PATH)) {
    console.log('Creating backup:', BACKUP_PATH);
    fs.copyFileSync(ASAR_PATH, BACKUP_PATH);
  } else {
    console.log('Reading clean source from backup:', BACKUP_PATH);
  }

  const headerInfo = asar.getRawHeader(BACKUP_PATH);
  const dataBaseOffset = 8 + headerInfo.headerSize;

  const jobs = [
    { rel: 'src\\main\\static\\main.bundle.js', fn: () => patchCoreBundle(BACKUP_PATH, 'src\\main\\static\\main.bundle.js', true) },
    { rel: 'src\\render\\static\\entryPoints\\main\\render.bundle.js', fn: () => patchCoreBundle(BACKUP_PATH, 'src\\render\\static\\entryPoints\\main\\render.bundle.js', false) },
    { rel: 'src\\render\\static\\entryPoints\\requestHandler\\requestHandler.bundle.js', fn: () => patchCoreBundle(BACKUP_PATH, 'src\\render\\static\\entryPoints\\requestHandler\\requestHandler.bundle.js', false) },
    { rel: 'src\\main\\static\\919.main.bundle.js', fn: () => patchUpdaterChunk(BACKUP_PATH, 'src\\main\\static\\919.main.bundle.js') },
  ];

  const patches = jobs.map(({ rel, fn }) => {
    const meta = getMeta(headerInfo.header, rel);
    const buf = fn();
    if (buf.length !== meta.size) {
      throw new Error(`Header size mismatch for ${rel}: ${buf.length} !== ${meta.size}`);
    }
    return { rel, offset: dataBaseOffset + Number(meta.offset), buf };
  });

  const fd = fs.openSync(ASAR_PATH, 'r+');
  try {
    for (const p of patches) {
      fs.writeSync(fd, p.buf, 0, p.buf.length, p.offset);
      console.log(`Patched in-place: ${p.rel} (${p.buf.length} bytes @ ${p.offset})`);
    }
  } finally {
    fs.closeSync(fd);
  }

  console.log('Done. Pro unlocked + auto-updates disabled + telemetry/bug-reporting disabled.');
}

main();
