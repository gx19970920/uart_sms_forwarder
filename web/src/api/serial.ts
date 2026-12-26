import apiClient from './client';
import type { ManagedDeviceStatus, SendSMSRequest } from './types';

// 发送短信
export const sendSMS = (data: SendSMSRequest) => {
  return apiClient.post('/serial/sms', data);
};

// 获取设备状态（包含移动网络信息）
export const getStatus = (deviceId?: string) => {
  const query = deviceId ? `?device_id=${encodeURIComponent(deviceId)}` : '';
  return apiClient.get(`/serial/status${query}`);
};

export const getStatuses = () => apiClient.get<ManagedDeviceStatus[]>('/serial/statuses');

// 设置飞行模式
export const setFlymode = (enabled: boolean, deviceId?: string) => {
  return apiClient.post('/serial/flymode', { enabled, deviceId });
};

// Configure incoming call auto-answer and call recording.
export const setCallRecording = (autoAnswer: boolean, record: boolean, deviceId?: string) => {
  return apiClient.post('/serial/call-recording', { autoAnswer, record, deviceId });
};

// Reboot MCU
export const rebootMcu = (deviceId?: string) => {
  const query = deviceId ? `?device_id=${encodeURIComponent(deviceId)}` : '';
  return apiClient.post(`/serial/reboot${query}`);
};

