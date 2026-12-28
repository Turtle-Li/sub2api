import { ApiError, check } from './config.mjs'

function extract(text) {
  check(typeof text === 'string', '模型响应缺少文本', 502)
  const chunk = /```(?:json)?\s*([\s\S]*?)```/i.exec(text)?.[1] || text
  let result
  try {
    result = JSON.parse(chunk.trim())
  } catch {
    throw new ApiError('模型未返回有效 JSON，请调整素材或规范后重试', 502)
  }
  check(result && typeof result === 'object' && !Array.isArray(result), '模型响应必须为 JSON 对象', 502)
  return result
}

export async function callStructuredJson(config, { systemPrompt, userPrompt, model, maxTokens = 8192 }) {
  check(config.apiKey, '未配置 WIKI_LLM_API_KEY', 503)
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), config.timeoutMs ?? 90000)
  try {
    const res = await fetch(`${config.baseUrl.replace(/\/+$/, '')}/chat/completions`, {
      method: 'POST',
      signal: controller.signal,
      redirect: 'error',
      headers: { Authorization: `Bearer ${config.apiKey}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        model: model || config.model,
        max_tokens: maxTokens,
        messages: [
          { role: 'system', content: systemPrompt },
          { role: 'user', content: userPrompt },
        ],
      }),
    })
    check(res.ok, `模型请求失败 HTTP ${res.status}`, 502)
    const chunks = []
    let size = 0
    for await (const chunk of res.body) {
      size += chunk.length
      check(size <= 2097152, '模型响应过大', 502)
      chunks.push(chunk)
    }
    const data = JSON.parse(Buffer.concat(chunks).toString('utf8'))
    const usage = {}
    for (const key of ['prompt_tokens', 'completion_tokens', 'total_tokens']) {
      if (Number.isSafeInteger(data.usage?.[key])) usage[key] = data.usage[key]
    }
    try {
      return { result: extract(data.choices?.[0]?.message?.content), usage }
    } catch (error) {
      error.usage = usage
      throw error
    }
  } catch (error) {
    if (error instanceof ApiError) throw error
    throw new ApiError(controller.signal.aborted ? '模型请求超时' : '模型连接失败或响应格式错误', 502)
  } finally {
    clearTimeout(timer)
  }
}
