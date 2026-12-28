// Trim equal edges, then compute an exact LCS only for a small middle.
// A large replacement remains a valid hunk; never allocate an unbounded matrix.
export function buildUnifiedDiff(oldText, newText, filePath) {
  const header = `--- a/${filePath}\n+++ b/${filePath}\n`
  const count = (s) => {
    let n = s && !s.endsWith('\n') ? 1 : 0
    for (let i = 0; i < s.length; i++) if (s[i] === '\n') n++
    return n
  }
  if (oldText === newText) return { path: filePath, diff: '', additions: 0, deletions: 0 }
  const total = count(oldText) + count(newText)
  if (total > 50000 || oldText.length + newText.length > 2000000) {
    const additions = count(newText),
      deletions = count(oldText)
    return {
      path: filePath,
      additions,
      deletions,
      truncated: true,
      diff: `${header}@@ -${+!!deletions},${deletions} +${+!!additions},${additions} @@\n- [原文过长]\n+ [新文本过长，请查看完整文件]`,
    }
  }
  const a = oldText.match(/[^\n]*\n|[^\n]+$/g) || []
  const b = newText.match(/[^\n]*\n|[^\n]+$/g) || []
  let start = 0,
    endA = a.length,
    endB = b.length
  while (start < endA && a[start] === b[start]) start++
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--
    endB--
  }
  const m = endA - start,
    n = endB - start,
    width = n + 1
  const exact = (m + 1) * width <= 500000
  const dp = exact ? new Uint32Array((m + 1) * width) : null
  if (dp)
    for (let i = m - 1; i >= 0; i--)
      for (let j = n - 1; j >= 0; j--) {
        const k = i * width + j
        dp[k] = a[start + i] === b[start + j] ? 1 + dp[k + width + 1] : Math.max(dp[k + width], dp[k + 1])
      }
  let additions = 0,
    deletions = 0,
    body = '',
    truncated = false
  function emit(prefix, line) {
    if (body.length >= 64000) {
      truncated = true
      return
    }
    if (line.length > 64000) {
      line = line.slice(0, 64000) + '…\n'
      truncated = true
    }
    body += prefix + line + (line.endsWith('\n') ? '' : '\n\\ No newline at end of file\n')
  }
  const first = Math.max(0, start - 3),
    tail = Math.min(3, a.length - endA)
  for (let i = first; i < start; i++) emit(' ', a[i])
  for (let i = 0, j = 0; i < m || j < n;) {
    const k = i * width + j
    if (i < m && j < n && a[start + i] === b[start + j]) {
      emit(' ', a[start + i++])
      j++
    } else if (i < m && (!dp || j === n || dp[k + width] >= dp[k + 1])) {
      emit('-', a[start + i++])
      deletions++
    } else {
      emit('+', b[start + j++])
      additions++
    }
  }
  for (let i = 0; i < tail; i++) emit(' ', a[endA + i])
  const range = (end) => `${first + (end + tail > first ? 1 : 0)},${end + tail - first}`
  return {
    path: filePath,
    additions,
    deletions,
    truncated,
    diff: `${header}@@ -${range(endA)} +${range(endB)} @@\n${body}${truncated ? '… 预览已截断' : ''}`,
  }
}
