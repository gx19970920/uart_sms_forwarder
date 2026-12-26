import apiClient from './client';

export type RecordingDirection = 'uplink' | 'downlink' | 'mixed';

export interface CallRecording {
  id: string;
  deviceId?: string;
  deviceName?: string;
  from: string;
  startedAt: number;
  endedAt?: number;
  sampleRate: number;
  format: string;
  quality?: string;
  uplinkBytes: number;
  downlinkBytes: number;
  chunks: number;
  status: string;
  error?: string;
}

export const listCallRecordings = () => {
  return apiClient.get<CallRecording[]>('/call-recordings');
};

export const deleteCallRecording = (id: string) => {
  return apiClient.delete(`/call-recordings/${encodeURIComponent(id)}`);
};

const fetchRecordingPcm = async (id: string, direction: RecordingDirection) => {
  const token = localStorage.getItem('token');
  const response = await fetch(`/api/call-recordings/${encodeURIComponent(id)}/${direction}`, {
    headers: {
      ...(token ? {Authorization: `Bearer ${token}`} : {}),
    },
  });

  if (response.status === 401) {
    localStorage.removeItem('token');
    localStorage.removeItem('username');
    window.location.href = '/login';
    throw new Error('unauthorized');
  }

  if (!response.ok) {
    throw new Error(await response.text());
  }

  return response.blob();
};

const writeString = (view: DataView, offset: number, value: string) => {
  for (let i = 0; i < value.length; i += 1) {
    view.setUint8(offset + i, value.charCodeAt(i));
  }
};

const pcmToWav = async (pcmBlob: Blob, sampleRate: number) => {
  const pcm = await pcmBlob.arrayBuffer();
  const headerSize = 44;
  const wav = new ArrayBuffer(headerSize + pcm.byteLength);
  const view = new DataView(wav);
  const channels = 1;
  const bitsPerSample = 16;
  const byteRate = sampleRate * channels * bitsPerSample / 8;
  const blockAlign = channels * bitsPerSample / 8;

  writeString(view, 0, 'RIFF');
  view.setUint32(4, 36 + pcm.byteLength, true);
  writeString(view, 8, 'WAVE');
  writeString(view, 12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, channels, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, byteRate, true);
  view.setUint16(32, blockAlign, true);
  view.setUint16(34, bitsPerSample, true);
  writeString(view, 36, 'data');
  view.setUint32(40, pcm.byteLength, true);
  new Uint8Array(wav, headerSize).set(new Uint8Array(pcm));

  return new Blob([wav], {type: 'audio/wav'});
};

export const getCallRecordingWav = async (
  recording: Pick<CallRecording, 'id' | 'sampleRate'>,
  direction: RecordingDirection,
) => {
  const pcmBlob = await fetchRecordingPcm(recording.id, direction);
  return pcmToWav(pcmBlob, recording.sampleRate || 8000);
};

export const downloadCallRecording = async (
  recording: Pick<CallRecording, 'id' | 'sampleRate'>,
  direction: RecordingDirection,
) => {
  const blob = await getCallRecordingWav(recording, direction);
  const url = window.URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = `${recording.id}-${direction}.wav`;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.URL.revokeObjectURL(url);
};
