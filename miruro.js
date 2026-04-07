const { chromium } = require('playwright');

async function run(title, ep, lang) {
  ep = parseInt(ep) || 1;
  lang = (lang || 'sub').toLowerCase();
  
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({
    userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/122 Safari/537.36'
  });

  let m3u8 = null;
  page.on('request', req => {
    const u = req.url();
    if (!m3u8 && (u.includes('.m3u8') || u.includes('/m3u8?'))) {
      m3u8 = u;
    }
  });

  try {
 
    await page.goto(`https://www.miruro.tv/search?query=${encodeURIComponent(title)}`, { 
      waitUntil: 'domcontentloaded', timeout: 20000 
    });
    await page.waitForTimeout(3000);

    
    const html = await page.content();
    process.stderr.write('[miruro] page length: ' + html.length + '\n');

 
    const links = await page.$$eval('a', els => 
      els.map(e => ({ href: e.href, text: e.textContent?.trim() }))
         .filter(e => e.href.includes('/watch/') || e.href.includes('/anime/'))
    );
    
    process.stderr.write('[miruro] found ' + links.length + ' watch links\n');
    
    if (!links.length) {
      process.stdout.write(JSON.stringify({ error: 'No results on Miruro' }));
      return;
    }

    const titleLower = title.toLowerCase();
    let best = links[0];
    for (const l of links) {
      if (l.text.toLowerCase().includes(titleLower)) { best = l; break; }
    }

    process.stderr.write('[miruro] watching: ' + best.href + '\n');
    
   
    const watchUrl = best.href.includes('?') 
      ? best.href + `&ep=${ep}` 
      : best.href + `?ep=${ep}`;
      
    await page.goto(watchUrl, { waitUntil: 'domcontentloaded', timeout: 20000 });
    
   
    for (let i = 0; i < 12; i++) {
      if (m3u8) break;
      await page.waitForTimeout(1000);
    }

    if (m3u8) {
      process.stdout.write(JSON.stringify({ url: m3u8, type: 'direct', source: 'miruro' }));
    } else {
      process.stdout.write(JSON.stringify({ error: 'No stream found' }));
    }
  } catch(e) {
    process.stderr.write('[miruro] error: ' + e.message + '\n');
    process.stdout.write(JSON.stringify({ error: e.message }));
  } finally {
    await browser.close();
  }
}

const [,, title, ep, lang] = process.argv;
run(title || '', ep || '1', lang || 'sub');
