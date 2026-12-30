<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { Events } from '@wailsio/runtime';
import { CollectionService } from '../bindings/github.com/Doupq/WebCollector';
import { MAX_BATCH_URLS, parseURLs, runBatch, type BatchItem, type BatchStatus } from './batch';
import type {
  CollectionProgressEvent,
  CollectionResponse,
  CollectionTaskInfo,
} from '../bindings/github.com/Doupq/WebCollector/models';
import type { PageDiagnostics } from '../bindings/github.com/Doupq/WebCollector/internal/collector/models';

type TaskStatus = 'idle' | 'queued' | 'running' | 'completed' | 'failed' | 'canceled';

const pageURL = ref('');
const outputRoot = ref('');
const defaultOutputRoot = ref('');
const taskID = ref('');
const taskStatus = ref<TaskStatus>('idle');
const taskError = ref('');
const result = ref<CollectionResponse | null>(null);
const taskHistory = ref<CollectionTaskInfo[]>([]);
const historyError = ref('');
const pageDiagnostics = ref<PageDiagnostics | null>(null);
const isCancelling = ref(false);
const pageFetchDone = ref(false);
const pageParseDone = ref(false);
const downloadProgress = ref({
  total: 0,
  completed: 0,
  succeeded: 0,
  failed: 0,
  canceled: 0,
  skipped: 0,
});
const resourceEvents = ref<Record<string, { type: string; url: string; status: string }>>({});
const latestMessage = ref('等待开始采集');
let stopProgressListener: (() => void) | undefined;
let taskSelectionVersion = 0;
const batchItems = ref<BatchItem[]>([]);
const batchRunning = ref(false);
let batchStopRequested = false;
let batchTaskID = '';
const preview = ref<{ url: string; title: string; items: { url: string; type: string }[] } | null>(
  null,
);
const selected = ref<string[]>([]);
const showThumbnails = ref(false);
const isPreviewing = ref(false);
const useLogin = ref(false);
const loginNotice = ref('');
const snapshotBusy = ref(false);
const snapshotSequence = ref(1);
const snapshotInfo = ref<{ url: string; title: string; htmlPath: string; capturedAt: string } | null>(null);
const snapshotError = ref('');
const historyQuery = ref('');
const historyStatus = ref('');
const filteredHistory = computed(() => {
  const query = historyQuery.value.trim().toLowerCase();
  return taskHistory.value.filter(
    (item) =>
      (!historyStatus.value || item.status === historyStatus.value) &&
      (!query || `${item.result?.page.title ?? ''} ${item.url}`.toLowerCase().includes(query)),
  );
});

const isBusy = computed(
  () =>
    isPreviewing.value ||
    snapshotBusy.value ||
    batchRunning.value ||
    taskStatus.value === 'queued' ||
    taskStatus.value === 'running',
);
const batchDone = computed(
  () =>
    batchItems.value.filter((item) => item.status !== 'pending' && item.status !== 'running')
      .length,
);
const downloadStageDone = computed(
  () =>
    taskStatus.value === 'completed' ||
    (downloadProgress.value.total > 0 &&
      downloadProgress.value.completed >= downloadProgress.value.total),
);
const progressPercent = computed(() => {
  const total = downloadProgress.value.total;
  if (total <= 0) return taskStatus.value === 'completed' ? 100 : 0;
  return Math.min(100, Math.round((downloadProgress.value.completed / total) * 100));
});
const imageItems = computed(() =>
  Object.values(resourceEvents.value).filter((item) => item.type === 'image'),
);
const audioItems = computed(() =>
  Object.values(resourceEvents.value).filter((item) => item.type === 'audio'),
);
const linkCount = computed(() => result.value?.page.links?.length ?? 0);
const pageImageCount = computed(() => result.value?.page.images?.length ?? 0);
const pageAudioCount = computed(() => result.value?.page.audios?.length ?? 0);
const statusLabel = computed(
  () =>
    ({
      idle: '尚未开始',
      queued: '等待执行',
      running: '正在采集',
      completed: '采集完成',
      failed: '采集失败',
      canceled: '已取消',
    })[taskStatus.value],
);
const statusClass = computed(() => 'status-' + taskStatus.value);

function pageStageLabel(stage: string) {
  return (
    (
      {
        validation: '网址校验',
        page_fetch: '网页请求',
        page_parse: '网页解析',
        completed: '采集完成',
      } as Record<string, string>
    )[stage] || stage
  );
}

function pageErrorKindLabel(kind?: string) {
  if (!kind) return '无';
  return (
    (
      {
        invalid_url: '网址无效',
        timeout: '请求超时',
        canceled: '请求已取消',
        too_large: '网页超过大小限制',
        http_error: 'HTTP 状态异常',
        redirect_error: '重定向异常',
        network_error: '网络连接异常',
        parse_error: '网页解析失败',
      } as Record<string, string>
    )[kind] || kind
  );
}

function resetProgress() {
  pageFetchDone.value = false;
  pageParseDone.value = false;
  downloadProgress.value = {
    total: 0,
    completed: 0,
    succeeded: 0,
    failed: 0,
    canceled: 0,
    skipped: 0,
  };
  resourceEvents.value = {};
  result.value = null;
  pageDiagnostics.value = null;
  taskError.value = '';
  latestMessage.value = '正在创建采集任务';
}

function applyTaskInfo(info: CollectionTaskInfo | null) {
  if (!info) return;
  taskStatus.value = info.status as TaskStatus;
  if (info.error) taskError.value = info.error;
  if (info.pageDiagnostics) pageDiagnostics.value = info.pageDiagnostics;
  if (info.result) {
    result.value = info.result;
    pageDiagnostics.value = info.result.pageDiagnostics ?? pageDiagnostics.value;
  }
  isCancelling.value = batchRunning.value && batchStopRequested;
}

async function refreshTask(id = taskID.value) {
  if (!id) return;
  const info = await CollectionService.GetCollectionTask(id);
  // A history selection may change while the backend request is in flight.
  // Never let a stale response overwrite the currently selected task.
  if (taskID.value !== id || !info || info.id !== id) return;
  applyTaskInfo(info);
}

async function loadTaskHistory() {
  try {
    taskHistory.value = (await CollectionService.ListCollectionTasks()) ?? [];
    historyError.value = '';
  } catch (error) {
    historyError.value = error instanceof Error ? error.message : String(error);
  }
}

function showHistoryTask(info: CollectionTaskInfo) {
  taskSelectionVersion++;
  // Clear all task-specific state before applying a historical snapshot.
  result.value = null;
  resourceEvents.value = {};
  taskError.value = '';
  pageDiagnostics.value = null;
  isCancelling.value = false;
  latestMessage.value = '正在载入历史任务';
  taskID.value = info.id;
  applyTaskInfo(info);
  pageFetchDone.value = Boolean(info.result || info.pageDiagnostics);
  pageParseDone.value = Boolean(info.result);
  if (info.result) {
    const downloads = info.result.downloads;
    downloadProgress.value = {
      total: downloads.total,
      completed: downloads.succeeded + downloads.failed + downloads.canceled + downloads.skipped,
      succeeded: downloads.succeeded,
      failed: downloads.failed,
      canceled: downloads.canceled,
      skipped: downloads.skipped,
    };
    // Rebuild the per-resource view from persisted download items.
    for (const item of downloads.items ?? []) {
      const key = item.resource.type + ':' + item.resource.url;
      resourceEvents.value[key] = {
        type: item.resource.type,
        url: item.resource.url,
        status: item.status,
      };
    }
  } else {
    downloadProgress.value = {
      total: 0,
      completed: 0,
      succeeded: 0,
      failed: 0,
      canceled: 0,
      skipped: 0,
    };
  }
  latestMessage.value = '已载入历史任务';
}

function taskStatusText(status: string) {
  return (
    (
      {
        pending: '待处理',
        queued: '等待执行',
        running: '正在采集',
        completed: '已完成',
        failed: '失败',
        canceled: '已取消',
      } as Record<string, string>
    )[status] || status
  );
}

function formatTaskDate(value: string) {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}

async function retryHistoryTask(info: CollectionTaskInfo) {
  if (isBusy.value) return;
  pageURL.value = info.url;
  useLogin.value = info.useBrowser;
  selected.value = [...(info.selected ?? [])];
  preview.value = info.selected != null
    ? {
        url: info.url,
        title: info.result?.page.title ?? '',
        items: info.selected.map((url) => ({
          url,
          type: info.result?.page.audios?.includes(url) || /\.(mp3|wav|ogg|flac|m4a)(?:$|[?#])/i.test(url)
            ? 'audio'
            : 'image',
        })),
      }
    : null;
  await startCollection();
}

async function deleteHistoryTask(id: string) {
  try {
    await CollectionService.DeleteCollectionTask(id);
    if (taskID.value === id) {
      taskID.value = '';
      resetProgress();
      taskStatus.value = 'idle';
      isCancelling.value = false;
      latestMessage.value = '已删除当前任务记录';
    }
    await loadTaskHistory();
  } catch (error) {
    historyError.value = error instanceof Error ? error.message : String(error);
  }
}

async function clearTaskHistory() {
  try {
    await CollectionService.ClearCollectionHistory();
    if (!isBusy.value) {
      taskID.value = '';
      resetProgress();
      taskStatus.value = 'idle';
      isCancelling.value = false;
      latestMessage.value = '历史记录已清空';
    }
    await loadTaskHistory();
  } catch (error) {
    historyError.value = error instanceof Error ? error.message : String(error);
  }
}

function handleProgress(event: CollectionProgressEvent) {
  if (!event || event.taskId !== taskID.value) return;
  if (event.message) latestMessage.value = event.message;
  if (event.stage === 'page_fetch' && event.completed > 0) pageFetchDone.value = true;
  if (event.stage === 'page_parse' && event.completed > 0) pageParseDone.value = true;

  if (event.stage === 'resource_download') {
    downloadProgress.value = {
      total: event.total,
      completed: event.completed,
      succeeded: event.succeeded,
      failed: event.failed,
      canceled: event.canceled,
      skipped: event.skipped,
    };
    if (event.resourceType && event.resourceUrl) {
      const key = event.resourceType + ':' + event.resourceUrl;
      resourceEvents.value[key] = {
        type: event.resourceType,
        url: event.resourceUrl,
        status: event.resourceStatus || 'pending',
      };
    }
  }

  if (event.taskStatus) {
    taskStatus.value = event.taskStatus as TaskStatus;
    if (['completed', 'failed', 'canceled'].includes(event.taskStatus)) {
      const completedTaskID = event.taskId;
      void refreshTask(completedTaskID).then(() => {
        if (taskID.value === completedTaskID) return loadTaskHistory();
      });
    }
  }
}

// A preview only applies to the single URL it was made from.
const activePreview = computed(() =>
  preview.value?.url === pageURL.value.trim() ? preview.value : null,
);

async function loadPreview() {
  if (isBusy.value) return;
  taskError.value = '';
  preview.value = null;
  isPreviewing.value = true;
  try {
    const urls = parseURLs(pageURL.value);
    if (urls.length > 1) throw new Error('预览只支持单个网址；多个网址请直接开始采集。');
    const page = useLogin.value
      ? await CollectionService.PreviewCollectionWithLogin(urls[0])
      : await CollectionService.PreviewCollection(urls[0]);
    if (!page) throw new Error('后端没有返回预览结果。');
    const items = [
      ...(page.images ?? []).map((url) => ({ url, type: 'image' })),
      ...(page.audios ?? []).map((url) => ({ url, type: 'audio' })),
    ];
    showThumbnails.value = false;
    selected.value = items.map((item) => item.url);
    preview.value = { url: pageURL.value.trim(), title: page.title, items };
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
  } finally {
    isPreviewing.value = false;
  }
}

async function openLoginBrowser() {
  if (isBusy.value) return;
  taskError.value = '';
  loginNotice.value = '';
  try {
    const [first] = parseURLs(pageURL.value);
    await CollectionService.OpenLoginBrowser(first);
    useLogin.value = true;
    preview.value = null;
    loginNotice.value = '请在弹出的浏览器中登录，完成后保持浏览器开着，回到这里开始采集。';
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
  }
}

async function saveCurrentDOMSnapshot() {
  if (isBusy.value || snapshotBusy.value) return;
  const directory = outputRoot.value.trim();
  if (!directory) {
    snapshotError.value = '请先设置快照保存目录。';
    return;
  }
  snapshotBusy.value = true;
  snapshotError.value = '';
  try {
    const info = await CollectionService.SaveCurrentDOMSnapshot(directory, snapshotSequence.value);
    if (!info) throw new Error('后端没有返回页面快照信息。');
    snapshotInfo.value = info;
    snapshotSequence.value += 1;
  } catch (error) {
    snapshotError.value = error instanceof Error ? error.message : String(error);
  } finally {
    snapshotBusy.value = false;
  }
}

async function clearLoginData() {
  if (isBusy.value) return;
  try {
    await CollectionService.ClearLoginData();
    preview.value = null;
    loginNotice.value = '已清除登录数据。';
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
  }
}

async function collectOne(url: string): Promise<{ status: BatchStatus; error?: string }> {
  taskID.value = '';
  resetProgress();
  taskStatus.value = 'queued';
  try {
    const chosen = activePreview.value;
    let info = useLogin.value
      ? chosen
        ? await CollectionService.StartCollectionWithLogin(url, outputRoot.value.trim(), [
            ...selected.value,
          ])
        : await CollectionService.StartCollectionWithLoginAll(url, outputRoot.value.trim())
      : chosen
        ? await CollectionService.StartCollectionSelected(url, outputRoot.value.trim(), [
            ...selected.value,
          ])
        : await CollectionService.StartCollection(url, outputRoot.value.trim());
    if (!info) throw new Error('后端没有返回采集任务。');
    batchTaskID = info.id;
    taskID.value = info.id;
    applyTaskInfo(info);
    // Cancel may have been pressed while the task was being created.
    if (batchStopRequested) await CollectionService.CancelCollectionTask(info.id);
    await loadTaskHistory();
    // Poll rather than rely on events: a fast task can finish before its ID is known.
    while (info.status === 'queued' || info.status === 'running') {
      await new Promise((resolve) => setTimeout(resolve, 500));
      info = await CollectionService.GetCollectionTask(batchTaskID);
      if (!info) throw new Error('采集任务记录已丢失。');
    }
    applyTaskInfo(info);
    await loadTaskHistory();
    return { status: info.status as BatchStatus, error: info.error };
  } catch (error) {
    taskStatus.value = 'failed';
    taskError.value = error instanceof Error ? error.message : String(error);
    throw error;
  } finally {
    batchTaskID = '';
  }
}

async function startCollection() {
  if (isBusy.value) return;
  let urls: string[];
  try {
    urls = parseURLs(pageURL.value);
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
    return;
  }

  batchItems.value = urls.map((url) => ({ url, status: 'pending' }));
  batchStopRequested = false;
  isCancelling.value = false;
  batchRunning.value = true;
  try {
    await runBatch(batchItems.value, collectOne, () => batchStopRequested);
  } finally {
    batchRunning.value = false;
    isCancelling.value = false;
    preview.value = null;
  }
}

async function cancelCollection() {
  if (!isBusy.value) return;
  batchStopRequested = true;
  isCancelling.value = true;
  const id = batchTaskID;
  if (!id) return;
  try {
    await CollectionService.CancelCollectionTask(id);
    latestMessage.value = '已发送取消请求，正在停止当前操作…';
  } catch (error) {
    isCancelling.value = false;
    taskError.value = error instanceof Error ? error.message : String(error);
  }
}

async function openPath(path: string) {
  if (!path) return;
  try {
    await CollectionService.OpenPath(path);
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
  }
}

onMounted(async () => {
  stopProgressListener = Events.On(
    'collection:progress',
    (event: { data: CollectionProgressEvent }) => handleProgress(event.data),
  );
  await loadTaskHistory();
  try {
    defaultOutputRoot.value = await CollectionService.GetDefaultOutputDir();
    outputRoot.value = defaultOutputRoot.value;
  } catch (error) {
    taskError.value = error instanceof Error ? error.message : String(error);
  }
});

onUnmounted(() => {
  stopProgressListener?.();
});
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="brand">
        <div class="brand-mark"><span></span><span></span><span></span></div>
        <div>
          <div class="brand-name">WebCollector</div>
          <div class="brand-caption">网页内容采集工具</div>
        </div>
      </div>
      <div class="topbar-meta"><span class="connection-dot"></span> 本地桌面采集</div>
    </header>

    <main class="workspace">
      <section class="intro">
        <div class="eyebrow">WEB CONTENT EXTRACTOR</div>
        <h1>把网页内容，<span>完整收集下来。</span></h1>
        <p>
          输入网页地址，自动解析正文、链接、图片和音频，并整理为可迁移的 Markdown 与 JSON 资料包。
        </p>
      </section>

      <section class="panel collection-panel">
        <div class="section-heading">
          <div>
            <h2>新建采集任务</h2>
            <p>支持公开访问的 HTTP / HTTPS 网页</p>
          </div>
          <span class="panel-step">01 / COLLECT</span>
        </div>
        <form class="collection-form" @submit.prevent="startCollection">
          <label for="page-url">网页地址（每行一个，可批量）</label>
          <div class="url-input-wrap">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <circle cx="12" cy="12" r="9"></circle>
              <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18"></path>
            </svg>
            <textarea
              id="page-url"
              v-model="pageURL"
              rows="3"
              spellcheck="false"
              placeholder="https://example.com/article"
              :disabled="isBusy"
            ></textarea>
          </div>
          <div class="output-label-row">
            <label for="output-dir">保存位置</label>
            <button class="text-button" type="button" @click="outputRoot = defaultOutputRoot">
              恢复默认
            </button>
          </div>
          <div class="url-input-wrap output-input-wrap">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path
                d="M3 7.5A1.5 1.5 0 0 1 4.5 6H10l2 2h7.5A1.5 1.5 0 0 1 21 9.5v8a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z"
              ></path>
            </svg>
            <input
              id="output-dir"
              v-model="outputRoot"
              type="text"
              placeholder="留空时使用默认保存目录"
              :disabled="isBusy"
            />
          </div>
          <p class="field-hint">
            每个网址单独创建文件夹，一次最多 {{ MAX_BATCH_URLS }} 个。默认位置：{{
              defaultOutputRoot || '正在读取…'
            }}
          </p>
          <div class="login-row">
            <label
              ><input
                v-model="useLogin"
                type="checkbox"
                :disabled="isBusy"
                @change="preview = null"
              />
              用浏览器读取（登录页面、动态网页）</label
            >
            <button class="text-button" type="button" :disabled="isBusy" @click="openLoginBrowser">
              打开浏览器登录
            </button>
            <button class="text-button" type="button" :disabled="isBusy" @click="clearLoginData">
              清除登录
            </button>
          </div>
          <p v-if="loginNotice" class="field-hint">{{ loginNotice }}</p>
          <div class="snapshot-tools">
            <button
              class="cancel-button"
              type="button"
              :disabled="isBusy || snapshotBusy || !useLogin"
              @click="saveCurrentDOMSnapshot"
            >
              {{ snapshotBusy ? '正在保存页面…' : '保存当前页面快照' }}
            </button>
            <span class="field-hint">仅读取当前登录浏览器页面，不会点击页面控件。</span>
          </div>
          <p v-if="snapshotError" class="error-message">{{ snapshotError }}</p>
          <div v-if="snapshotInfo" class="snapshot-result">
            <strong>页面快照已保存</strong>
            <span>{{ snapshotInfo.title || '未命名页面' }}</span>
            <code>{{ snapshotInfo.htmlPath }}</code>
            <button class="text-button" type="button" @click="openPath(snapshotInfo.htmlPath)">打开 HTML</button>
          </div>
          <div class="form-actions">
            <button class="primary-button" type="submit" :disabled="isBusy">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 5 11 7-11 7z"></path></svg>
              {{
                batchRunning
                  ? `正在采集 ${Math.min(batchDone + 1, batchItems.length)} / ${batchItems.length}`
                  : '开始采集'
              }}
            </button>
            <button class="cancel-button" type="button" :disabled="isBusy" @click="loadPreview">
              {{ isPreviewing ? '正在读取…' : '预览并选择资源' }}
            </button>
            <button
              v-if="isBusy && !isPreviewing"
              class="cancel-button"
              type="button"
              @click="cancelCollection"
              :disabled="isCancelling"
            >
              {{ isCancelling ? '正在取消…' : '取消任务' }}
            </button>
          </div>
          <div v-if="activePreview && !batchRunning" class="preview-box">
            <div class="preview-toolbar">
              <strong
                >{{ activePreview.title || '未命名网页' }}：已选 {{ selected.length }} /
                {{ activePreview.items.length }}</strong
              >
              <button
                class="text-button"
                type="button"
                @click="selected = activePreview.items.map((item) => item.url)"
              >
                全选
              </button>
              <button class="text-button" type="button" @click="selected = []">全不选</button>
              <label><input v-model="showThumbnails" type="checkbox" /> 缩略图</label>
            </div>
            <p v-if="!activePreview.items.length" class="field-hint">
              没有发现图片或音频，开始采集将只保存正文。
            </p>
            <ul class="preview-list">
              <li v-for="item in activePreview.items" :key="item.type + item.url">
                <label>
                  <input v-model="selected" type="checkbox" :value="item.url" />
                  <img
                    v-if="showThumbnails && item.type === 'image'"
                    :src="item.url"
                    alt=""
                    loading="lazy"
                    referrerpolicy="no-referrer"
                  />
                  <span :title="item.url"
                    >{{ item.type === 'audio' ? '♫ ' : '' }}{{ item.url }}</span
                  >
                </label>
              </li>
            </ul>
          </div>
          <ul v-if="batchItems.length > 1" class="batch-list">
            <li v-for="item in batchItems" :key="item.url">
              <span class="history-status" :class="'history-' + item.status">{{
                taskStatusText(item.status)
              }}</span>
              <span class="batch-url" :title="item.error || item.url">{{ item.url }}</span>
              <small v-if="item.error">{{ item.error }}</small>
            </li>
          </ul>
        </form>
      </section>

      <section class="panel progress-panel">
        <div class="section-heading">
          <div>
            <h2>采集进度</h2>
            <p>实时显示网页解析与资源下载状态</p>
          </div>
          <span class="status-pill" :class="statusClass"><i></i>{{ statusLabel }}</span>
        </div>
        <div class="pipeline">
          <div
            class="pipeline-step"
            :class="{
              'step-done': pageFetchDone,
              'step-active': taskStatus === 'running' && !pageFetchDone,
            }"
          >
            <div class="step-icon">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M4 5h16v14H4zM4 9h16M8 7h.01M11 7h.01"></path>
              </svg>
            </div>
            <div>
              <strong>获取网页</strong><span>{{ pageFetchDone ? '已完成' : '等待中' }}</span>
            </div>
            <b>{{ pageFetchDone ? '✓' : '1' }}</b>
          </div>
          <div class="pipeline-connector"></div>
          <div
            class="pipeline-step"
            :class="{
              'step-done': pageParseDone,
              'step-active': taskStatus === 'running' && pageFetchDone && !pageParseDone,
            }"
          >
            <div class="step-icon">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M6 3h9l4 4v14H6zM14 3v5h5M9 12h7M9 16h7"></path>
              </svg>
            </div>
            <div>
              <strong>解析内容</strong><span>{{ pageParseDone ? '已完成' : '等待中' }}</span>
            </div>
            <b>{{ pageParseDone ? '✓' : '2' }}</b>
          </div>
          <div class="pipeline-connector"></div>
          <div
            class="pipeline-step"
            :class="{
              'step-active': taskStatus === 'running' && pageParseDone && !downloadStageDone,
              'step-done': downloadStageDone,
            }"
          >
            <div class="step-icon">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M4 7h16v13H4zM8 7V4h8v3M8 12h8M8 16h5"></path>
              </svg>
            </div>
            <div>
              <strong>下载资源</strong
              ><span>{{
                downloadProgress.total
                  ? downloadProgress.completed + ' / ' + downloadProgress.total + ' 项'
                  : downloadStageDone
                    ? '无需下载资源'
                    : '等待中'
              }}</span>
            </div>
            <b>{{ downloadStageDone ? '✓' : '3' }}</b>
          </div>
        </div>

        <div class="download-overview">
          <div class="progress-title-row">
            <span>资源下载进度</span><strong>{{ progressPercent }}%</strong>
          </div>
          <div class="progress-track">
            <div class="progress-fill" :style="{ width: progressPercent + '%' }"></div>
          </div>
          <div class="stats-grid">
            <div>
              <strong>{{ downloadProgress.total }}</strong
              ><span>资源总数</span>
            </div>
            <div>
              <strong class="stat-success">{{ downloadProgress.succeeded }}</strong
              ><span>成功</span>
            </div>
            <div>
              <strong class="stat-failed">{{ downloadProgress.failed }}</strong
              ><span>失败</span>
            </div>
            <div>
              <strong>{{ downloadProgress.skipped }}</strong
              ><span>重复跳过</span>
            </div>
          </div>
          <div class="media-summary">
            <div>
              <span class="media-icon image-icon">▧</span><span>图片已处理</span
              ><strong>{{ imageItems.length }}</strong>
            </div>
            <div>
              <span class="media-icon audio-icon">♫</span><span>音频已处理</span
              ><strong>{{ audioItems.length }}</strong>
            </div>
          </div>
        </div>
        <div class="live-message">
          <span class="pulse-dot" :class="{ 'pulse-off': !isBusy }"></span>{{ latestMessage }}
        </div>
        <div v-if="taskError" class="error-message">{{ taskError }}</div>
        <section v-if="pageDiagnostics" class="page-diagnostics">
          <div class="diagnostics-heading">
            <strong>页面诊断信息</strong><span>{{ pageStageLabel(pageDiagnostics.stage) }}</span>
          </div>
          <div class="diagnostics-grid">
            <div>
              <span>HTTP 状态码</span><strong>{{ pageDiagnostics.httpStatusCode ?? '—' }}</strong>
            </div>
            <div>
              <span>Content-Type</span><strong>{{ pageDiagnostics.contentType || '—' }}</strong>
            </div>
            <div>
              <span>响应大小</span
              ><strong>{{
                pageDiagnostics.sizeBytes != null
                  ? pageDiagnostics.sizeBytes.toLocaleString() + ' bytes'
                  : '—'
              }}</strong>
            </div>
            <div>
              <span>请求耗时</span><strong>{{ pageDiagnostics.durationMs }} ms</strong>
            </div>
            <div>
              <span>解析耗时</span><strong>{{ pageDiagnostics.parseDurationMs }} ms</strong>
            </div>
            <div>
              <span>重定向次数</span><strong>{{ pageDiagnostics.redirectCount ?? 0 }}</strong>
            </div>
            <div>
              <span>错误类型</span
              ><strong>{{ pageErrorKindLabel(pageDiagnostics.errorKind) }}</strong>
            </div>
          </div>
          <div class="diagnostics-url">
            <span>请求网址</span><code>{{ pageDiagnostics.url }}</code>
          </div>
          <div class="diagnostics-url">
            <span>最终网址</span><code>{{ pageDiagnostics.finalUrl || '请求未完成' }}</code>
          </div>
          <p v-if="pageDiagnostics.error" class="diagnostics-error">{{ pageDiagnostics.error }}</p>
        </section>
        <div v-if="isCancelling" class="notice-message">正在等待后端停止当前下载任务…</div>
      </section>

      <section class="panel history-panel">
        <div class="section-heading">
          <div>
            <h2>采集历史</h2>
            <p>历史记录保存在本机，重启应用后仍可查看</p>
          </div>
          <button
            v-if="taskHistory.length"
            class="text-button"
            type="button"
            :disabled="batchRunning"
            @click="clearTaskHistory"
          >
            清空历史
          </button>
        </div>
        <p v-if="historyError" class="error-message">{{ historyError }}</p>
        <div v-if="!taskHistory.length" class="history-empty">暂无采集历史</div>
        <div v-if="taskHistory.length" class="history-filter">
          <input v-model="historyQuery" type="search" placeholder="搜索标题或网址" />
          <select v-model="historyStatus">
            <option value="">全部状态</option>
            <option value="completed">已完成</option>
            <option value="failed">失败</option>
            <option value="canceled">已取消</option>
          </select>
        </div>
        <p v-if="taskHistory.length && !filteredHistory.length" class="history-empty">
          没有符合条件的记录
        </p>
        <div v-for="item in filteredHistory" :key="item.id" class="history-row">
          <button
            class="history-main"
            type="button"
            :disabled="batchRunning"
            @click="showHistoryTask(item)"
          >
            <span class="history-status" :class="'history-' + item.status">{{
              taskStatusText(item.status)
            }}</span>
            <span class="history-url">{{ item.result?.page.title || item.url }}</span>
            <span class="history-date">{{ formatTaskDate(item.createdAt) }}</span>
          </button>
          <button
            v-if="item.status === 'failed' || item.status === 'canceled'"
            class="history-retry"
            type="button"
            :disabled="isBusy"
            @click="retryHistoryTask(item)"
          >
            重试
          </button>
          <button
            class="history-delete"
            type="button"
            :disabled="batchRunning || item.status === 'queued' || item.status === 'running'"
            @click="deleteHistoryTask(item.id)"
          >
            删除
          </button>
        </div>
      </section>

      <section v-if="result" class="panel result-panel">
        <div class="section-heading">
          <div>
            <h2>采集结果</h2>
            <p>资料包已保存，可以直接打开查看</p>
          </div>
          <span class="panel-step">02 / RESULT</span>
        </div>
        <div class="result-title">
          <div class="result-file-icon">文</div>
          <div class="result-title-text">
            <h3>{{ result.page.title || '未命名网页' }}</h3>
            <a :href="result.page.url" target="_blank" rel="noreferrer">{{ result.page.url }}</a>
          </div>
        </div>
        <p v-if="result.page.description" class="result-description">
          {{ result.page.description }}
        </p>
        <div class="result-counts">
          <span
            >链接 <b>{{ linkCount }}</b></span
          ><span
            >图片 <b>{{ pageImageCount }}</b></span
          >
          <span
            >音频 <b>{{ pageAudioCount }}</b></span
          ><span
            >下载成功 <b>{{ result.downloads.succeeded }}</b></span
          >
        </div>
        <div class="result-paths">
          <div class="path-row">
            <span>结果目录</span><code>{{ result.outputDir }}</code
            ><button type="button" @click="openPath(result.outputDir)">打开</button>
          </div>
          <div class="path-row">
            <span>Markdown</span><code>{{ result.markdownPath }}</code
            ><button type="button" @click="openPath(result.markdownPath)">打开</button>
          </div>
          <div class="path-row">
            <span>JSON</span><code>{{ result.jsonPath }}</code
            ><button type="button" @click="openPath(result.jsonPath)">打开</button>
          </div>
        </div>
        <details class="content-preview">
          <summary>预览网页正文</summary>
          <pre>{{ result.page.text || '网页没有提取到正文文本。' }}</pre>
        </details>
      </section>

      <footer class="app-footer">
        <span>WebCollector <b>·</b> 本地优先，数据保存在自己的电脑</span>
        <span>Wails 3 · Go · Vue 3</span>
      </footer>
    </main>
  </div>
</template>
