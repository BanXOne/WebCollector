// Sequential batch collection. Free of Vue and Wails imports so it can be tested with node.

export const MAX_BATCH_URLS = 50

export type BatchStatus = 'pending' | 'running' | 'completed' | 'failed' | 'canceled'

export interface BatchItem {
  url: string
  status: BatchStatus
  error?: string
}

/** One URL per line; blank lines and exact duplicates are dropped. */
export function parseURLs(input: string): string[] {
  const urls = [...new Set(input.split(/\r?\n/).map(line => line.trim()).filter(Boolean))]
  if (!urls.length) throw new Error('请输入需要采集的网页地址。')
  if (urls.length > MAX_BATCH_URLS) throw new Error(`一次最多采集 ${MAX_BATCH_URLS} 个网址。`)
  for (const url of urls) {
    let protocol = ''
    try {
      protocol = new URL(url).protocol
    } catch {
      // Reported below together with unsupported protocols.
    }
    if (protocol !== 'http:' && protocol !== 'https:') {
      throw new Error(`网址格式不正确（只支持 HTTP / HTTPS）：${url}`)
    }
  }
  return urls
}

/**
 * Runs the items one at a time. A failed item does not stop the batch;
 * once shouldStop() is true the remaining items are marked canceled.
 */
export async function runBatch(
  items: BatchItem[],
  collect: (url: string) => Promise<{ status: BatchStatus; error?: string }>,
  shouldStop: () => boolean,
): Promise<void> {
  for (const item of items) {
    if (shouldStop()) {
      item.status = 'canceled'
      continue
    }
    item.status = 'running'
    try {
      const outcome = await collect(item.url)
      item.status = outcome.status
      item.error = outcome.error
    } catch (error) {
      item.status = 'failed'
      item.error = error instanceof Error ? error.message : String(error)
    }
  }
}
