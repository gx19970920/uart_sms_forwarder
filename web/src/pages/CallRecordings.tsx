import {useEffect, useMemo, useState} from 'react';
import {Download, Mic, PhoneCall, RefreshCw, Settings, Trash2} from 'lucide-react';
import {useMutation, useQuery, useQueryClient} from '@tanstack/react-query';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Card, CardContent, CardHeader, CardTitle} from '@/components/ui/card';
import {Switch} from '@/components/ui/switch';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {
  deleteCallRecording,
  downloadCallRecording,
  getCallRecordingWav,
  listCallRecordings,
  type CallRecording,
  type RecordingDirection,
} from '@/api/call_recordings';
import {getStatuses, setCallRecording} from '@/api/serial';

const PAGE_SIZE = 15;

const text = {
  title: '\u901a\u8bdd\u5f55\u97f3',
  subtitle: '\u9ed8\u8ba4\u64ad\u653e\u5408\u6210\u5f55\u97f3\uff0c\u4e5f\u53ef\u67e5\u770b\u4e0a\u884c\u548c\u4e0b\u884c\u539f\u59cb\u97f3\u8f68\u3002',
  refresh: '\u5237\u65b0',
  settings: '\u6765\u7535\u5904\u7406\u8bbe\u7f6e',
  device: '\u8bbe\u5907',
  autoAnswer: '\u81ea\u52a8\u63a5\u542c\u6765\u7535',
  autoAnswerDesc: '\u8bbe\u5907\u6536\u5230\u6765\u7535\u540e\u81ea\u52a8\u63a5\u542c',
  recordOnAnswer: '\u63a5\u542c\u65f6\u5f55\u97f3',
  recordOnAnswerDesc: '\u4fdd\u5b58\u4e0a\u4e0b\u884c PCM\uff0c\u5e76\u5728\u540e\u7aef\u5408\u6210\u4e3a\u5355\u6761\u5f55\u97f3',
  submit: '\u4e0b\u53d1\u8bbe\u7f6e',
  records: '\u5f55\u97f3\u8bb0\u5f55',
  empty: '\u6682\u65e0\u5f55\u97f3\u8bb0\u5f55',
  phone: '\u6765\u7535\u53f7\u7801',
  time: '\u5f55\u97f3\u65f6\u95f4',
  duration: '\u603b\u65f6\u957f',
  format: '\u683c\u5f0f',
  status: '\u72b6\u6001',
  mixed: '\u5408\u6210\u5f55\u97f3',
  raw: '\u539f\u59cb\u97f3\u8f68',
  actions: '\u64cd\u4f5c',
  uplink: '\u4e0a\u884c\u5f55\u97f3',
  downlink: '\u4e0b\u884c\u5f55\u97f3',
  unknown: '\u672a\u77e5\u53f7\u7801',
  noAudio: '\u6682\u65e0\u97f3\u9891',
  loading: '\u52a0\u8f7d\u4e2d',
  play: '\u7f51\u9875\u64ad\u653e',
  downloadWav: '\u4e0b\u8f7d WAV',
  delete: '\u5220\u9664',
  first: '\u9996\u9875',
  prev: '\u4e0a\u4e00\u9875',
  next: '\u4e0b\u4e00\u9875',
  last: '\u5c3e\u9875',
  confirmDelete: '\u786e\u5b9a\u5220\u9664\u8fd9\u6761\u901a\u8bdd\u5f55\u97f3\u5417\uff1f\u5220\u9664\u540e\u4e0d\u53ef\u6062\u590d\u3002',
  loadFailed: '\u52a0\u8f7d\u64ad\u653e\u5931\u8d25\uff0c\u5f55\u97f3\u6587\u4ef6\u53ef\u80fd\u8fd8\u672a\u751f\u6210',
  downloadFailed: '\u4e0b\u8f7d\u5931\u8d25\uff0c\u5f55\u97f3\u6587\u4ef6\u53ef\u80fd\u8fd8\u672a\u751f\u6210',
  settingOk: '\u901a\u8bdd\u5f55\u97f3\u8bbe\u7f6e\u5df2\u4e0b\u53d1',
  settingFailed: '\u8bbe\u7f6e\u5931\u8d25\uff0c\u8bf7\u786e\u8ba4\u8bbe\u5907\u5df2\u8fde\u63a5',
  deleteOk: '\u5f55\u97f3\u5df2\u5220\u9664',
  deleteFailed: '\u5220\u9664\u5931\u8d25',
  recording: '\u5f55\u97f3\u4e2d',
  finished: '\u5df2\u5b8c\u6210',
  stopped: '\u5df2\u505c\u6b62',
  noAudioStatus: '\u65e0\u97f3\u9891\u6570\u636e',
  error: '\u5f02\u5e38',
  minute: '\u5206',
  second: '\u79d2',
  totalPrefix: '\u5171',
  currentPage: '\u5f53\u524d\u7b2c',
  pageSuffix: '\u9875',
};

const directionText: Record<RecordingDirection, string> = {
  mixed: text.mixed,
  uplink: text.uplink,
  downlink: text.downlink,
};

const formatTime = (seconds?: number) => {
  if (!seconds) return '-';
  return new Date(seconds * 1000).toLocaleString('zh-CN');
};

const formatDuration = (item: CallRecording) => {
  if (!item.endedAt || !item.startedAt) return item.status === 'recording' ? text.recording : '-';
  const total = Math.max(0, item.endedAt - item.startedAt);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${minutes}${text.minute}${seconds.toString().padStart(2, '0')}${text.second}`;
};

const formatBytes = (bytes: number) => {
  if (!bytes) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
};

const mixedBytes = (item: CallRecording) => Math.max(item.uplinkBytes || 0, item.downlinkBytes || 0);

const statusText: Record<string, string> = {
  recording: text.recording,
  finished: text.finished,
  stopped: text.stopped,
  no_audio: text.noAudioStatus,
  error: text.error,
};

function RecordingPlayer({recording, direction, bytes, compact = false}: {
  recording: CallRecording;
  direction: RecordingDirection;
  bytes: number;
  compact?: boolean;
}) {
  const [audioUrl, setAudioUrl] = useState<string>();

  useEffect(() => {
    return () => {
      if (audioUrl) window.URL.revokeObjectURL(audioUrl);
    };
  }, [audioUrl]);

  const playMutation = useMutation({
    mutationFn: async () => {
      const blob = await getCallRecordingWav(recording, direction);
      return window.URL.createObjectURL(blob);
    },
    onSuccess: (url) => {
      setAudioUrl((oldUrl) => {
        if (oldUrl) window.URL.revokeObjectURL(oldUrl);
        return url;
      });
    },
    onError: (error) => {
      console.error('load recording audio failed:', error);
      toast.error(text.loadFailed);
    },
  });

  const downloadMutation = useMutation({
    mutationFn: () => downloadCallRecording(recording, direction),
    onError: (error) => {
      console.error('download recording failed:', error);
      toast.error(text.downloadFailed);
    },
  });

  if (!bytes) {
    return <span className="text-xs text-gray-400">{text.noAudio}</span>;
  }

  return (
    <div className={compact ? 'space-y-2' : 'min-w-[260px] space-y-2'}>
      <div className="text-xs text-gray-500">{formatBytes(bytes)}</div>
      {audioUrl ? (
        <audio className="h-9 w-full max-w-[280px]" src={audioUrl} controls preload="metadata"/>
      ) : (
        <Button variant="outline" size="sm" onClick={() => playMutation.mutate()} disabled={playMutation.isPending}>
          <Mic/>
          {playMutation.isPending ? text.loading : text.play}
        </Button>
      )}
      <Button
        variant="outline"
        size="sm"
        onClick={() => downloadMutation.mutate()}
        disabled={downloadMutation.isPending}
      >
        <Download/>
        {text.downloadWav}
      </Button>
    </div>
  );
}

export default function CallRecordings() {
  const [autoAnswer, setAutoAnswer] = useState(true);
  const [record, setRecord] = useState(true);
  const [selectedDeviceId, setSelectedDeviceId] = useState('');
  const [page, setPage] = useState(1);
  const queryClient = useQueryClient();

  const recordingsQuery = useQuery({
    queryKey: ['callRecordings'],
    queryFn: listCallRecordings,
    refetchInterval: 10000,
  });
  const devicesQuery = useQuery({queryKey: ['serialDevices'], queryFn: getStatuses, refetchInterval: 10000});
  const devices = devicesQuery.data ?? [];
  const activeDeviceId = selectedDeviceId || devices[0]?.id || '';

  const settingsMutation = useMutation({
    mutationFn: () => setCallRecording(autoAnswer, record, activeDeviceId || undefined),
    onSuccess: () => toast.success(text.settingOk),
    onError: (error) => {
      console.error('set call recording failed:', error);
      toast.error(text.settingFailed);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteCallRecording(id),
    onSuccess: () => {
      toast.success(text.deleteOk);
      queryClient.invalidateQueries({queryKey: ['callRecordings']});
    },
    onError: (error) => {
      console.error('delete recording failed:', error);
      toast.error(text.deleteFailed);
    },
  });

  const recordings = recordingsQuery.data ?? [];
  const pageCount = Math.max(1, Math.ceil(recordings.length / PAGE_SIZE));
  const safePage = Math.min(page, pageCount);
  const pagedRecordings = useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return recordings.slice(start, start + PAGE_SIZE);
  }, [recordings, safePage]);

  useEffect(() => {
    if (page !== safePage) setPage(safePage);
  }, [page, safePage]);

  const pageNumbers = useMemo(() => {
    const start = Math.max(1, Math.min(safePage - 2, Math.max(1, pageCount - 4)));
    const end = Math.min(pageCount, start + 4);
    return Array.from({length: end - start + 1}, (_, index) => start + index);
  }, [pageCount, safePage]);

  const handleDelete = (id: string) => {
    if (!window.confirm(text.confirmDelete)) return;
    deleteMutation.mutate(id);
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-bold text-gray-900">{text.title}</h1>
          <p className="mt-1 text-sm text-gray-500">{text.subtitle}</p>
        </div>
        <Button variant="outline" onClick={() => recordingsQuery.refetch()} disabled={recordingsQuery.isFetching}>
          <RefreshCw className={recordingsQuery.isFetching ? 'animate-spin' : ''}/>
          {text.refresh}
        </Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <Settings className="text-blue-600"/>
            {text.settings}
          </CardTitle>
        </CardHeader>
        <CardContent>
          <div className="grid gap-4 md:grid-cols-[minmax(180px,0.7fr)_1fr_1fr_auto] md:items-center">
            {devices.length > 1 && (
              <div>
                <div className="mb-2 text-sm font-medium text-gray-900">{text.device}</div>
                <Select value={activeDeviceId} onValueChange={setSelectedDeviceId}>
                  <SelectTrigger aria-label={text.device}><SelectValue/></SelectTrigger>
                  <SelectContent>
                    {devices.map((device) => <SelectItem key={device.id} value={device.id}>{device.name}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
            )}
            <label className="flex items-center justify-between gap-4 rounded-lg border p-4">
              <span>
                <span className="block text-sm font-medium text-gray-900">{text.autoAnswer}</span>
                <span className="mt-1 block text-xs text-gray-500">{text.autoAnswerDesc}</span>
              </span>
              <Switch checked={autoAnswer} onCheckedChange={setAutoAnswer}/>
            </label>
            <label className="flex items-center justify-between gap-4 rounded-lg border p-4">
              <span>
                <span className="block text-sm font-medium text-gray-900">{text.recordOnAnswer}</span>
                <span className="mt-1 block text-xs text-gray-500">{text.recordOnAnswerDesc}</span>
              </span>
              <Switch checked={record} onCheckedChange={setRecord}/>
            </label>
            <Button onClick={() => settingsMutation.mutate()} disabled={settingsMutation.isPending}>
              <PhoneCall/>
              {text.submit}
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <Mic className="text-green-600"/>
            {text.records}
          </CardTitle>
        </CardHeader>
        <CardContent>
          {recordings.length === 0 ? (
            <div className="flex min-h-56 flex-col items-center justify-center rounded-lg border border-dashed text-gray-400">
              <Mic className="mb-3 h-10 w-10 opacity-40"/>
              <p className="text-sm">{text.empty}</p>
            </div>
          ) : (
            <div className="space-y-4">
              <div className="overflow-x-auto">
                <table className="w-full min-w-[1180px] text-sm">
                  <thead>
                    <tr className="border-b text-left text-xs font-medium text-gray-500">
                      <th className="py-3 pr-4">{text.phone}</th>
                      <th className="py-3 pr-4">{text.time}</th>
                      <th className="py-3 pr-4">{text.duration}</th>
                      <th className="py-3 pr-4">{text.format}</th>
                      <th className="py-3 pr-4">{text.status}</th>
                      <th className="py-3 pr-4">{text.mixed}</th>
                      <th className="py-3 pr-4">{text.raw}</th>
                      <th className="py-3 pr-4">{text.actions}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {pagedRecordings.map((item) => (
                      <tr key={item.id} className="border-b align-top last:border-0">
                        <td className="py-3 pr-4 font-medium text-gray-900">
                          <div>{item.from || text.unknown}</div>
                          {item.deviceName && <div className="mt-1 text-xs font-normal text-gray-500">{item.deviceName}</div>}
                        </td>
                        <td className="py-3 pr-4 text-gray-600">{formatTime(item.startedAt)}</td>
                        <td className="py-3 pr-4 text-gray-600">{formatDuration(item)}</td>
                        <td className="py-3 pr-4 font-mono text-xs text-gray-600">
                          {item.format}<br/>{item.sampleRate || 8000}Hz
                        </td>
                        <td className="py-3 pr-4">
                          <span className="rounded-full bg-gray-100 px-2 py-1 text-xs text-gray-700">
                            {statusText[item.status] ?? item.status}
                          </span>
                          {item.error && <div className="mt-1 max-w-[220px] text-xs text-red-600">{item.error}</div>}
                        </td>
                        <td className="py-3 pr-4">
                          <div className="mb-1 text-xs font-medium text-gray-700">{directionText.mixed}</div>
                          <RecordingPlayer recording={item} direction="mixed" bytes={mixedBytes(item)}/>
                        </td>
                        <td className="py-3 pr-4">
                          <div className="grid gap-3 md:grid-cols-2">
                            <div>
                              <div className="mb-1 text-xs font-medium text-gray-700">{directionText.uplink}</div>
                              <RecordingPlayer recording={item} direction="uplink" bytes={item.uplinkBytes} compact/>
                            </div>
                            <div>
                              <div className="mb-1 text-xs font-medium text-gray-700">{directionText.downlink}</div>
                              <RecordingPlayer recording={item} direction="downlink" bytes={item.downlinkBytes} compact/>
                            </div>
                          </div>
                        </td>
                        <td className="py-3 pr-4">
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => handleDelete(item.id)}
                            disabled={deleteMutation.isPending}
                            className="text-red-600 hover:text-red-700"
                          >
                            <Trash2/>
                            {text.delete}
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              <div className="flex flex-col gap-3 border-t pt-4 sm:flex-row sm:items-center sm:justify-between">
                <div className="text-sm text-gray-500">
                  {text.totalPrefix} {recordings.length} {text.records} · {text.currentPage} {safePage} / {pageCount} {text.pageSuffix}
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button variant="outline" size="sm" disabled={safePage === 1} onClick={() => setPage(1)}>{text.first}</Button>
                  <Button variant="outline" size="sm" disabled={safePage === 1} onClick={() => setPage((value) => Math.max(1, value - 1))}>{text.prev}</Button>
                  {pageNumbers.map((pageNumber) => (
                    <Button
                      key={pageNumber}
                      variant={pageNumber === safePage ? 'default' : 'outline'}
                      size="sm"
                      onClick={() => setPage(pageNumber)}
                    >
                      {pageNumber}
                    </Button>
                  ))}
                  <Button variant="outline" size="sm" disabled={safePage === pageCount} onClick={() => setPage((value) => Math.min(pageCount, value + 1))}>{text.next}</Button>
                  <Button variant="outline" size="sm" disabled={safePage === pageCount} onClick={() => setPage(pageCount)}>{text.last}</Button>
                </div>
              </div>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
