

const http  = require('http');
const https = require('https');
const urlMod = require('url');

const PORT = 8081;

const HIANIME_APIS = [
  'https://api-aniwatch.onrender.com',          
  'https://animeapi.skin',                       
  'https://aniwatch.tuncay.be',
];


const CONSUMET_APIS = [
  'https://public-miruro-consumet-api.vercel.app',
  'https://api.consumet.org',
];


function get(rawUrl, timeoutMs = 12000, extraHeaders = {}) {
  return new Promise((resolve, reject) => {
    let parsed;
    try { parsed = new URL(rawUrl); } catch(e) { return reject(new Error('bad url: ' + rawUrl)); }

    const lib = parsed.protocol === 'https:' ? https : http;
    const req = lib.request({
      hostname: parsed.hostname,
      path: parsed.pathname + parsed.search,
      method: 'GET',
      headers: {
        'User-Agent': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/122',
        'Accept': 'application/json, */*',
        'Accept-Language': 'en-US,en;q=0.9',
        ...extraHeaders,
      },
      timeout: timeoutMs,
    }, res => {
      const chunks = [];
      res.on('data', c => chunks.push(c));
      res.on('end', () => {
        const body = Buffer.concat(chunks).toString();
        resolve({ status: res.statusCode, body });
      });
    });
    req.on('timeout', () => { req.destroy(); reject(new Error('timeout')); });
    req.on('error', reject);
    req.end();
  });
}

async function getJSON(url, timeout = 12000, headers = {}) {
  const res = await get(url, timeout, headers);
  if (res.status !== 200) throw new Error(`HTTP ${res.status} from ${url.slice(0,60)}`);
  return JSON.parse(res.body);
}

async function tryAll(hosts, path, timeout = 12000, headers = {}) {
  for (const host of hosts) {
    try {
      const data = await getJSON(host + path, timeout, headers);
      log(`✓ ${host}${path.slice(0, 50)}`);
      return data;
    } catch(e) {
      log(`✗ ${host}: ${e.message}`);
    }
  }
  throw new Error('All hosts failed for: ' + path);
}

function log(msg) {
  process.stderr.write(`[stream-svc] ${msg}\n`);
}


async function hiAnimeSearch(query) {
  const data = await tryAll(HIANIME_APIS, `/api/v2/hianime/search?q=${encodeURIComponent(query)}&page=1`);
  const animes = data?.data?.animes || [];
  if (!animes.length) throw new Error('No HiAnime results for: ' + query);
  return animes;
}

async function hiAnimeGetEpisodes(animeId) {
  
  const data = await tryAll(HIANIME_APIS, `/api/v2/hianime/anime/${encodeURIComponent(animeId)}/episodes`);
  const eps = data?.data?.episodes || [];
  if (!eps.length) throw new Error('No episodes for: ' + animeId);
  return eps;
}

async function hiAnimeGetSources(episodeId, server = 'hd-1', category = 'sub') {
 
  const path = `/api/v2/hianime/episode/sources?animeEpisodeId=${encodeURIComponent(episodeId)}&server=${server}&category=${category}`;
  const data = await tryAll(HIANIME_APIS, path);
  return data?.data || data;
}


function scoreTitle(result, query) {
  const r = (result.name || result.title || '').toLowerCase();
  const q = query.toLowerCase();
  if (r === q) return 200;
  if (r.startsWith(q)) return 150;
  if (r.includes(q)) return 100;
  const qw = q.split(/\s+/);
  const rw = r.split(/\s+/);
  const hits = qw.filter(w => w.length > 2 && rw.includes(w)).length;
  let score = Math.round((hits / Math.max(qw.length, 1)) * 80);
  if (/\b(ova|ona|movie|special)\b/.test(r) && !/\b(ova|ona|movie|special)\b/.test(q)) score -= 60;
  return score;
}



async function consumetGetAnimeId(anilistId) {
  const data = await tryAll(CONSUMET_APIS, `/meta/anilist/info/${anilistId}?provider=zoro`);
  if (data?.id) return data.id;
  throw new Error('No Zoro ID for AniList: ' + anilistId);
}

async function consumetGetEpisodes(zoroId) {
  const data = await tryAll(CONSUMET_APIS, `/anime/zoro/info?id=${encodeURIComponent(zoroId)}`);
  if (data?.episodes?.length) return data.episodes;
  throw new Error('No episodes for Zoro ID: ' + zoroId);
}

async function consumetGetStream(episodeId, server = 'vidcloud') {
  return tryAll(CONSUMET_APIS, `/anime/zoro/watch?episodeId=${encodeURIComponent(episodeId)}&server=${server}`);
}


async function resolve(query, epNum, lang, anilistId) {
  epNum = parseInt(epNum) || 1;
  lang  = (lang || 'sub').toLowerCase();

  log(`resolving "${query}" ep${epNum} ${lang} alId=${anilistId}`);

  
  try {
    log('Strategy A: HiAnime API');

    let animeId = null;

   
    const results = await hiAnimeSearch(query);
    const scored = results
      .map(r => ({ ...r, _score: scoreTitle(r, query) }))
      .sort((a, b) => b._score - a._score);

    log(`HiAnime results: ${scored.slice(0,3).map(r => r.name + '(' + r._score + ')').join(', ')}`);

    if (scored[0]?._score >= 0) {
      animeId = scored[0].id;
    }

    if (!animeId) throw new Error('No usable HiAnime result');

    
    const episodes = await hiAnimeGetEpisodes(animeId);
    log(`HiAnime: ${episodes.length} episodes for ${animeId}`);

    const targetEp = episodes.find(e => e.number === epNum) || episodes[epNum - 1];
    if (!targetEp) throw new Error(`Episode ${epNum} not found (total: ${episodes.length})`);

    log(`episode: ${targetEp.episodeId || targetEp.id}`);

    const epId = targetEp.episodeId || targetEp.id;

   
    const servers = lang === 'dub'
      ? ['hd-1', 'hd-2', 'megacloud']
      : ['hd-1', 'hd-2', 'megacloud'];

    for (const server of servers) {
      try {
        log(`trying server=${server} category=${lang}`);
        const srcData = await hiAnimeGetSources(epId, server, lang);

        const sources = srcData?.sources || srcData?.data?.sources || [];
        if (!sources.length) {
          log(`no sources from ${server}`);
          continue;
        }

        const subs = srcData?.tracks || srcData?.subtitles || srcData?.data?.tracks || [];
        const intro = srcData?.intro || srcData?.data?.intro || null;
        const outro = srcData?.outro || srcData?.data?.outro || null;

        const best = sources.find(s => s.quality === '1080p')
          || sources.find(s => s.quality === 'default')
          || sources.find(s => s.isM3U8 !== false)
          || sources[0];

        const streamUrl = best.url || best.file;
        log(`✓ HiAnime/${server}: ${streamUrl.slice(0, 80)}`);

        return {
          url:       streamUrl,
          type:      'direct',
          isM3U8:    true,
          quality:   best.quality || 'auto',
          subtitles: subs.filter(t => t.kind === 'captions' || t.kind === 'subtitles' || !t.kind),
          intro,
          outro,
          server,
          source:   'hianime',
        };
      } catch (e) {
        log(`server ${server} failed: ${e.message}`);
      }
    }

    throw new Error('All HiAnime servers exhausted');

  } catch(e) {
    log(`Strategy A failed: ${e.message}`);
  }

 
  if (anilistId && anilistId !== 'null' && anilistId !== 'undefined' && anilistId !== '') {
    try {
      log(`Strategy B: Consumet/Zoro (alId=${anilistId})`);

      const zoroId = await consumetGetAnimeId(anilistId);
      log(`Zoro ID: ${zoroId}`);

      const episodes = await consumetGetEpisodes(zoroId);
      log(`Consumet: ${episodes.length} episodes`);

      const targetEp = episodes.find(e => e.number === epNum) || episodes[epNum - 1];
      if (!targetEp) throw new Error(`Episode ${epNum} not found`);

      for (const server of ['vidcloud', 'vidstreaming', 'megacloud']) {
        try {
          const streamData = await consumetGetStream(targetEp.id, server);
          const sources = streamData?.sources || [];
          if (!sources.length) continue;

          const best = sources.find(s => s.quality === '1080p')
            || sources.find(s => s.isM3U8)
            || sources[0];

          const streamUrl = best.url || best.file;
          log(`✓ Consumet/${server}: ${streamUrl.slice(0, 80)}`);

          return {
            url:       streamUrl,
            type:      'direct',
            isM3U8:    true,
            quality:   best.quality || 'default',
            subtitles: streamData.subtitles || [],
            intro:     streamData.intro || null,
            outro:     streamData.outro || null,
            server,
            source:    'consumet-zoro',
          };
        } catch(e) {
          log(`Consumet/${server}: ${e.message}`);
        }
      }
    } catch(e) {
      log(`Strategy B failed: ${e.message}`);
    }
  }

  throw new Error(`No stream found for "${query}" ep${epNum}`);
}


const server = http.createServer(async (req, res) => {
  const parsed = urlMod.parse(req.url, true);

  res.setHeader('Access-Control-Allow-Origin', '*');
  res.setHeader('Content-Type', 'application/json');

  if (req.method === 'OPTIONS') { res.writeHead(200); res.end('{}'); return; }

  if (parsed.pathname === '/health') {
    res.writeHead(200);
    res.end(JSON.stringify({ status: 'ok', port: PORT }));
    return;
  }

  if (parsed.pathname === '/stream') {
    const { q, ep, lang, alId } = parsed.query;
    if (!q) { res.writeHead(400); res.end(JSON.stringify({ error: 'missing ?q=' })); return; }

    try {
      const result = await resolve(q, ep || '1', lang || 'sub', alId || '');
      res.writeHead(200);
      res.end(JSON.stringify(result));
    } catch(e) {
      log(`FINAL ERROR: ${e.message}`);
      res.writeHead(404);
      res.end(JSON.stringify({ error: e.message }));
    }
    return;
  }

  res.writeHead(404);
  res.end(JSON.stringify({ error: 'Use /stream?q=title&ep=1&lang=sub&alId=123' }));
});

server.listen(PORT, () => {
  log(`listening on http://localhost:${PORT}`);
  log(`test: curl "http://localhost:${PORT}/stream?q=naruto&ep=1&alId=20"`);
});
