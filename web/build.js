'use strict';

const esbuild = require('esbuild');
const { execFile } = require('child_process');
const fs = require('fs');
const path = require('path');
const https = require('https');

const releaseOffline = process.argv[2] === '--release-offline';
const STATIC_DOWNLOADS = [
  { url: 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.min.js',        out: 'static/js/pdf.min.js' },
  { url: 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.worker.min.js', out: 'static/js/pdf.worker.min.js' },
  { url: 'https://cdnjs.cloudflare.com/ajax/libs/marked/15.0.0/marked.min.js', out: 'static/js/marked.min.js' },
  { url: 'https://cdn.jsdelivr.net/npm/dompurify@3.2.4/dist/purify.min.js', out: 'static/js/purify.min.js' },
];

function download(url, dest) {
  return new Promise((resolve, reject) => {
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    const file = fs.createWriteStream(dest);
    https.get(url, res => {
      if (res.statusCode !== 200) return reject(new Error(`HTTP ${res.statusCode} for ${url}`));
      res.pipe(file);
      file.on('finish', () => file.close(resolve));
    }).on('error', err => { fs.unlink(dest, () => {}); reject(err); });
  });
}

function syncAndMinifyLocales() {
  const localesDir = './static/locales';
  const sourceFile = 'en.json';
  const sourcePath = path.join(localesDir, sourceFile);
  
  if (!fs.existsSync(sourcePath)) return;
  let sourceData = JSON.parse(fs.readFileSync(sourcePath, 'utf8'));

  // Sort en.json itself first
  const sortedSource = {};
  Object.keys(sourceData).sort().forEach(k => { sortedSource[k] = sourceData[k]; });
  if (JSON.stringify(sourceData) !== JSON.stringify(sortedSource)) {
    fs.writeFileSync(sourcePath, JSON.stringify(sortedSource, null, 4), 'utf8');
    sourceData = sortedSource;
    console.log(`  sync  ${sourceFile}: sorted keys A-Z`);
  }

  const files = fs.readdirSync(localesDir);
  for (const file of files) {
    if (file.endsWith('.json') && !file.endsWith('.min.json')) {
      const filePath = path.join(localesDir, file);
      let content = JSON.parse(fs.readFileSync(filePath, 'utf8'));

      // Sync if not the source file
      if (file !== sourceFile) {
        let addedKeys = [];
        let removedKeys = [];
        
        const syncObjects = (src, tgt, prefix = '') => {
          const res = {};
          
          // Add/Update keys from source
          Object.keys(src).forEach(k => {
            const fullKey = prefix ? `${prefix}.${k}` : k;
            if (tgt[k] === undefined) {
              res[k] = src[k];
              addedKeys.push(fullKey);
            } else if (typeof src[k] === 'object' && src[k] !== null && !Array.isArray(src[k])) {
              res[k] = syncObjects(src[k], tgt[k] || {}, fullKey);
            } else {
              res[k] = tgt[k];
            }
          });

          // Check for keys to remove (present in tgt but not in src)
          Object.keys(tgt).forEach(k => {
            const fullKey = prefix ? `${prefix}.${k}` : k;
            if (src[k] === undefined) {
              removedKeys.push(fullKey);
            }
          });

          return res;
        };

        const syncedContent = syncObjects(sourceData, content);
        if (addedKeys.length > 0 || removedKeys.length > 0) {
          if (addedKeys.length > 0) console.log(`  sync  ${file}: added ${addedKeys.length} keys (${addedKeys.slice(0, 5).join(', ')}${addedKeys.length > 5 ? '...' : ''})`);
          if (removedKeys.length > 0) console.log(`  sync  ${file}: removed ${removedKeys.length} keys (${removedKeys.slice(0, 5).join(', ')}${removedKeys.length > 5 ? '...' : ''})`);
          
          // Sort keys
          const sorted = {};
          Object.keys(syncedContent).sort().forEach(k => { sorted[k] = syncedContent[k]; });
          content = sorted;
          fs.writeFileSync(filePath, JSON.stringify(content, null, 4), 'utf8');
        }
      }

      // Minify
      const minPath = path.join(localesDir, file.replace('.json', '.min.json'));
      fs.writeFileSync(minPath, JSON.stringify(content));
    }
  }
}

async function main() {
  const errors = [];

  function wrap(name, fn) {
    return fn().then(() => {
      console.log(`  ok  ${name}`);
    }).catch(err => {
      console.error(`  FAIL  ${name}: ${err.message}`);
      errors.push(name);
    });
  }

  // Copy node_module CSS/assets that @import references need at runtime
  function copyNodeModuleAssets() {
    const copies = [
      { src: 'node_modules/@fortawesome/fontawesome-free/css', dest: 'static/css/@fortawesome/fontawesome-free/css' },
      { src: 'node_modules/@fortawesome/fontawesome-free/webfonts', dest: 'static/css/@fortawesome/fontawesome-free/webfonts' },
      { src: 'node_modules/plyr/dist', dest: 'static/css/plyr/dist' },
      { src: 'node_modules/prismjs/themes', dest: 'static/css/prismjs/themes' },
    ];
    for (const { src, dest } of copies) {
      if (!fs.existsSync(src)) continue;
      fs.mkdirSync(dest, { recursive: true });
      for (const file of fs.readdirSync(src)) {
        const srcPath = path.join(src, file);
        const destPath = path.join(dest, file);
        if (fs.statSync(srcPath).isFile()) {
          fs.copyFileSync(srcPath, destPath);
        }
      }
    }
  }

  function buildTailwind() {
    return new Promise((resolve, reject) => {
      // const tailwindBin = path.join('node_modules', '.bin', 'tailwindcss');
      if (releaseOffline) {
        const cli = path.resolve('node_modules/@tailwindcss/cli/dist/index.mjs');
        execFile(process.execPath, [cli, '-i', 'static/css/input.css', '-o', 'static/css/tailwind.css', '--minify'], {windowsHide:true}, err => err ? reject(err) : resolve());
        return;
      }
      execFile('bun', ['run', 'tailwindcss', '-i', 'static/css/input.css', '-o', 'static/css/tailwind.css', '--minify'],
        { stdio: 'inherit', shell: process.platform === 'win32' },
        (err) => err ? reject(err) : resolve()
      );
    });
  }

  // JS files
  const jsBuilds = [
    { in: 'static/js/common.js',  out: 'static/js/common.min.js',  bundle: true },
  ];

  // CSS files
  const cssBuilds = [
    { in: 'static/css/style.css',   out: 'static/css/style.min.css',   bundle: true  },
  ];

  // Theme files — discover at runtime, skip already-minified
  const themesDir = 'static/themes';
  let themeBuilds = [];
  try {
    themeBuilds = fs.readdirSync(themesDir)
      .filter(f => f.endsWith('.css') && !f.endsWith('.min.css'))
      .map(f => ({
        in:  path.join(themesDir, f),
        out: path.join(themesDir, f.replace(/\.css$/, '.min.css')),
        bundle: false,
      }));
  } catch (err) {
    if (err.code !== 'ENOENT') throw err;
    console.warn(`  warn  ${themesDir} not found, skipping themes`);
  }

  const allBuilds = [...jsBuilds, ...cssBuilds, ...themeBuilds];

  copyNodeModuleAssets();

  if (releaseOffline) {
    if (process.argv.length !== 4) throw Error('provide an absolute verified vendor cache');
    // A fresh isolated checkout is required: Tailwind scans JS, so feeding
    // generated JS back into the scanner would make repeat builds unstable.
    if (fs.readdirSync('static/js').some(n=>n.endsWith('.min.js')) || fs.existsSync('static/css/tailwind.css')) throw Error('use fresh build snapshot');
    if (fs.lstatSync('node_modules').isSymbolicLink() || fs.realpathSync('node_modules') !== path.join(fs.realpathSync('.'),'node_modules')) throw Error('release toolchain must be installed in the snapshot');
    if (!fs.lstatSync('node_modules').isDirectory() || fs.realpathSync('node_modules') !== path.join(fs.realpathSync('.'), 'node_modules')) throw new Error('Physical local node_modules required for reproducible chunk paths');
    await buildTailwind();
    require('../scripts/legacy-assets-v2/vendor.cjs').stage(process.argv[3], path.resolve('static'));
  }
  const tasks = [
    ...(releaseOffline ? [] : [wrap('tailwind', buildTailwind)]),
    wrap('locales', () => Promise.resolve(syncAndMinifyLocales())),
    ...(releaseOffline ? [] : STATIC_DOWNLOADS).map(({ url, out }) => wrap(out, () => download(url, out))),
    ...allBuilds.map(({ in: entryPoint, out: outfile, bundle }) =>
      wrap(outfile, () => esbuild.build({
        entryPoints: [entryPoint],
        outfile,
        minify: true,
        bundle: !!bundle,
        external: bundle ? ['/static/*'] : [],
        loader: {
          '.woff': 'file',
          '.woff2': 'file',
          '.ttf': 'file',
          '.eot': 'file',
          '.svg': 'file',
        },
        assetNames: '../webfonts/[name]',
        logLevel: 'silent',
      }))
    ),
    // Vue-office viewer bundle
    wrap('static/js/vue-office.min.js', () => esbuild.build({
      entryPoints: ['static/js/vue-office-entry.js'],
      outfile: 'static/js/vue-office.min.js',
      minify: true,
      bundle: true,
      format: 'iife',
      globalName: 'VueOfficeInit',
      define: {
        '__VUE_OPTIONS_API__': 'true',
        '__VUE_PROD_DEVTOOLS__': 'false',
        '__VUE_PROD_HYDRATION_MISMATCH_DETAILS__': 'false',
        'process.env.NODE_ENV': '"production"',
      },
      logLevel: 'silent',
    })),
    // Script splitting build step
    wrap('static/js/script.min.js', () => esbuild.build({
      entryPoints: ['static/js/script.js'],
      outdir: 'static/js',
      entryNames: '[name].min',
      chunkNames: 'chunk-[hash].min',
      minify: true,
      bundle: true,
      splitting: true,
      format: 'esm',
      external: ['/static/*'],
      loader: {
        '.woff': 'file',
        '.woff2': 'file',
        '.ttf': 'file',
        '.eot': 'file',
        '.svg': 'file',
      },
      assetNames: '../webfonts/[name]',
      logLevel: 'silent',
    })),
  ];

  await Promise.all(tasks);

  if (errors.length > 0) {
    console.error(`\nBuild failed for: ${errors.join(', ')}`);
    process.exit(1);
  }

  console.log('\nBuild complete.');
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
