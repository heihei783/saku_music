#!/usr/bin/env node
'use strict'

/**
 * saku_music · 网易云音乐上游启动器
 *
 * 这里承载的是 https://github.com/NeteaseCloudMusicApiEnhanced/api-enhanced
 * （npm: @neteasecloudmusicapienhanced/api），它把网易云音乐的官方接口封装成
 * 一条 URL 一个接口的 HTTP 服务。
 *
 * 两种启动方式：
 *   1. 由 Go 网关托管：internal/upstream.Sidecar 会以子进程方式执行 `node app.js`
 *      并注入 PORT / HOST。
 *   2. 手动：在本目录 `npm install && npm start`，然后让网关以
 *      SAKU_NETEASE_BASE_URL=http://127.0.0.1:3000 SAKU_NETEASE_AUTOSTART=false 连接。
 *
 * 注意：必须像上游 app.js 一样先跑 generateConfig()，否则 xeapi/eapi 类接口
 * （例如 /song/url/v1、/song/url/match）会因为缺少匿名 token / xeapi 公钥而 404。
 */

const PORT = Number(process.env.PORT || 3000)
const HOST = process.env.HOST || '127.0.0.1'

let serveNcmApi
try {
  ;({ serveNcmApi } = require('@neteasecloudmusicapienhanced/api'))
} catch (error) {
  console.error('[saku] 找不到 @neteasecloudmusicapienhanced/api 依赖')
  console.error('[saku] 请先在本目录执行： npm install')
  console.error(error && error.message ? error.message : error)
  process.exit(1)
}

let generateConfig = null
try {
  generateConfig = require('@neteasecloudmusicapienhanced/api/generateConfig')
} catch (error) {
  console.warn('[saku] 未找到 generateConfig，跳过匿名 token / xeapi 公钥初始化')
}

async function main() {
  if (typeof generateConfig === 'function') {
    try {
      await generateConfig()
      console.log('[saku] 匿名 token / xeapi 公钥已就绪')
    } catch (error) {
      // 初始化失败不应阻塞启动：weapi 类接口仍然可用。
      console.warn('[saku] generateConfig 失败，部分接口可能不可用：', error && error.message ? error.message : error)
    }
  }

  const app = await serveNcmApi({ port: PORT, host: HOST, checkVersion: false })
  console.log(`[saku] api-enhanced 已启动: http://${HOST}:${PORT}`)
  return app
}

main().catch((error) => {
  console.error('[saku] api-enhanced 启动失败', error)
  process.exit(1)
})
