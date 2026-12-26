import {useEffect, useState} from 'react';
import {BellRing, Check, Loader2, Radio, Save, Send, ShieldCheck, Trash2, Unplug, WifiOff} from 'lucide-react';
import {useMutation, useQuery, useQueryClient} from '@tanstack/react-query';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Card, CardContent, CardDescription, CardHeader, CardTitle} from '@/components/ui/card';
import {Switch} from '@/components/ui/switch';
import {
    getDeviceAlertConfig,
    saveDeviceAlertConfig,
    testDeviceAlertChannel,
    type DeviceAlertConfig,
    type DeviceAlertConfigUpdate,
} from '@/api/property';
import {getStatuses} from '@/api/serial';

interface FormValues {
    enabled: boolean;
    deviceOfflineEnabled: boolean;
    mobileNetworkEnabled: boolean;
    networkStatusTimeoutSeconds: number;
    weComBotWebhook: string;
    weComBotWebhookConfigured: boolean;
    clearWeComBotWebhook: boolean;
    corpId: string;
    agentId: number;
    secret: string;
    secretConfigured: boolean;
    clearWeComAppSecret: boolean;
    toUser: string;
}

const emptyForm: FormValues = {
    enabled: false,
    deviceOfflineEnabled: true,
    mobileNetworkEnabled: true,
    networkStatusTimeoutSeconds: 45,
    weComBotWebhook: '',
    weComBotWebhookConfigured: false,
    clearWeComBotWebhook: false,
    corpId: '',
    agentId: 0,
    secret: '',
    secretConfigured: false,
    clearWeComAppSecret: false,
    toUser: '@all',
};

function toForm(config: DeviceAlertConfig): FormValues {
    return {
        enabled: config.enabled,
        deviceOfflineEnabled: config.deviceOfflineEnabled,
        mobileNetworkEnabled: config.mobileNetworkEnabled,
        networkStatusTimeoutSeconds: config.networkStatusTimeoutSeconds,
        weComBotWebhook: '',
        weComBotWebhookConfigured: config.weComBotWebhookConfigured,
        clearWeComBotWebhook: false,
        corpId: config.weComApp.corpId,
        agentId: config.weComApp.agentId,
        secret: '',
        secretConfigured: config.weComApp.secretConfigured,
        clearWeComAppSecret: false,
        toUser: config.weComApp.toUser || '@all',
    };
}

export default function DeviceAlertsConfig() {
    const queryClient = useQueryClient();
    const [form, setForm] = useState<FormValues>(emptyForm);

    const {data, isLoading} = useQuery({
        queryKey: ['deviceAlertConfig'],
        queryFn: getDeviceAlertConfig,
    });
    const devicesQuery = useQuery({
        queryKey: ['serialDevices'],
        queryFn: getStatuses,
        refetchInterval: 10000,
    });

    useEffect(() => {
        if (data) setForm(toForm(data));
    }, [data]);

    const saveMutation = useMutation({
        mutationFn: saveDeviceAlertConfig,
        onSuccess: (config) => {
            setForm(toForm(config));
            queryClient.setQueryData(['deviceAlertConfig'], config);
            toast.success('设备告警配置已保存');
        },
        onError: () => toast.error('保存失败，请检查参数后重试'),
    });

    const testMutation = useMutation({
        mutationFn: testDeviceAlertChannel,
        onSuccess: () => toast.success('测试通知已发送'),
        onError: () => toast.error('测试发送失败，请检查已保存的配置'),
    });

    const update = <K extends keyof FormValues>(key: K, value: FormValues[K]) => {
        setForm((current) => ({...current, [key]: value}));
    };

    const save = () => {
        const payload: DeviceAlertConfigUpdate = {
            enabled: form.enabled && (form.deviceOfflineEnabled || form.mobileNetworkEnabled),
            deviceOfflineEnabled: form.deviceOfflineEnabled,
            mobileNetworkEnabled: form.mobileNetworkEnabled,
            networkStatusTimeoutSeconds: Number(form.networkStatusTimeoutSeconds),
            weComBotWebhook: form.weComBotWebhook,
            clearWeComBotWebhook: form.clearWeComBotWebhook,
            weComApp: {
                corpId: form.corpId,
                agentId: Number(form.agentId),
                secret: form.secret,
                toUser: form.toUser,
            },
            clearWeComAppSecret: form.clearWeComAppSecret,
        };
        saveMutation.mutate(payload);
    };

    if (isLoading) {
        return <div className="flex min-h-56 items-center justify-center"><Loader2 className="size-5 animate-spin text-blue-600"/></div>;
    }

    const activeEvents = Number(form.deviceOfflineEnabled) + Number(form.mobileNetworkEnabled);

    return (
        <div className="mx-auto max-w-5xl space-y-5 pb-8">
            <div className="flex flex-col gap-3 border-b border-slate-200 pb-4 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h2 className="text-xl font-semibold text-slate-900">设备异常提醒</h2>
                    <p className="mt-1 text-sm text-slate-500">设备离线与移动网络异常</p>
                </div>
                <Button onClick={save} disabled={saveMutation.isPending} className="self-start bg-blue-600 hover:bg-blue-700 sm:self-auto">
                    {saveMutation.isPending ? <Loader2 className="animate-spin"/> : <Save/>}
                    保存配置
                </Button>
            </div>

            <section aria-label="两张 SIM 的告警监控状态" className="border border-slate-200 bg-white p-4 shadow-sm">
                <div className="mb-3 flex items-center justify-between gap-3">
                    <div className="text-sm font-semibold text-slate-900">SIM 告警监控范围</div>
                    <div className="text-xs text-slate-500">通知会明确标记对应 SIM/设备</div>
                </div>
                <div className="grid gap-2 sm:grid-cols-2">
                    {(devicesQuery.data ?? []).map((device) => {
                        const status = device.status;
                        const networkReady = Boolean(status?.mobile?.sim_ready && status.mobile.is_registered);
                        return <div key={device.id} className="flex items-center justify-between gap-3 border border-slate-200 bg-slate-50 px-3 py-2">
                            <div><div className="text-sm font-medium text-slate-900">{device.name}</div><div className="mt-0.5 text-xs text-slate-500">{status?.port_name || device.port}</div></div>
                            <div className={`text-xs font-medium ${status?.connected && networkReady ? 'text-emerald-700' : 'text-rose-700'}`}>{status?.connected ? (networkReady ? '设备与网络正常' : '网络异常') : '设备离线'}</div>
                        </div>;
                    })}
                </div>
            </section>

            <Card className="gap-4 rounded-lg border-slate-200 py-5 shadow-sm">
                <CardHeader className="px-5 pb-4">
                    <div className="flex items-center justify-between gap-4">
                        <div className="flex min-w-0 items-center gap-3">
                            <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-blue-50 text-blue-700"><BellRing size={19}/></div>
                            <div className="min-w-0">
                                <CardTitle className="text-base text-slate-900">监测规则</CardTitle>
                                <CardDescription className="mt-1">{activeEvents} 项事件已选择</CardDescription>
                            </div>
                        </div>
                        <Switch checked={form.enabled} onCheckedChange={(value) => update('enabled', value)} aria-label="启用设备异常提醒"/>
                    </div>
                </CardHeader>
                <CardContent className="space-y-1 px-5">
                    <div className="flex min-h-14 items-center justify-between gap-4 border-t border-slate-100 py-3">
                        <div className="flex items-center gap-3">
                            <Unplug size={18} className="text-amber-600"/>
                            <span className="text-sm font-medium text-slate-800">设备掉线</span>
                        </div>
                        <Switch checked={form.deviceOfflineEnabled} onCheckedChange={(value) => update('deviceOfflineEnabled', value)} aria-label="设备掉线提醒"/>
                    </div>
                    <div className="flex min-h-14 items-center justify-between gap-4 border-t border-slate-100 py-3">
                        <div className="flex items-center gap-3">
                            <WifiOff size={18} className="text-rose-600"/>
                            <span className="text-sm font-medium text-slate-800">移动网络信息异常</span>
                        </div>
                        <Switch checked={form.mobileNetworkEnabled} onCheckedChange={(value) => update('mobileNetworkEnabled', value)} aria-label="移动网络异常提醒"/>
                    </div>
                    <div className="grid gap-2 border-t border-slate-100 pt-4 sm:max-w-xs">
                        <label htmlFor="network-timeout" className="text-sm font-medium text-slate-700">网络状态超时（秒）</label>
                        <Input id="network-timeout" min={15} max={3600} type="number" value={form.networkStatusTimeoutSeconds}
                               onChange={(event) => update('networkStatusTimeoutSeconds', Number(event.target.value))}/>
                    </div>
                </CardContent>
            </Card>

            <Card className="gap-4 rounded-lg border-slate-200 py-5 shadow-sm">
                <CardHeader className="px-5 pb-4">
                    <div className="flex items-center gap-3">
                        <div className="flex size-9 items-center justify-center rounded-lg bg-emerald-50 text-emerald-700"><Radio size={19}/></div>
                        <div>
                            <CardTitle className="text-base text-slate-900">企业微信群机器人</CardTitle>
                            <CardDescription className="mt-1">{form.weComBotWebhookConfigured && !form.clearWeComBotWebhook ? '已配置' : '未配置'}</CardDescription>
                        </div>
                    </div>
                </CardHeader>
                <CardContent className="grid gap-4 px-5 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
                    <div className="grid gap-2">
                        <label htmlFor="wecom-webhook" className="text-sm font-medium text-slate-700">Webhook</label>
                        <Input id="wecom-webhook" type="password" autoComplete="off" value={form.weComBotWebhook}
                               placeholder={form.weComBotWebhookConfigured ? '已配置，留空保持不变' : 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'}
                               onChange={(event) => update('weComBotWebhook', event.target.value)}/>
                    </div>
                    <div className="flex gap-2">
                        {form.weComBotWebhookConfigured && !form.clearWeComBotWebhook && (
                            <Button variant="outline" size="icon" title="清除已保存的 Webhook" aria-label="清除已保存的 Webhook"
                                    onClick={() => update('clearWeComBotWebhook', true)}><Trash2/></Button>
                        )}
                        {form.clearWeComBotWebhook && (
                            <Button variant="outline" size="sm" onClick={() => update('clearWeComBotWebhook', false)}>保留</Button>
                        )}
                        <Button variant="outline" disabled={!form.weComBotWebhookConfigured || testMutation.isPending}
                                onClick={() => testMutation.mutate('bot')}><Send/>测试</Button>
                    </div>
                </CardContent>
            </Card>

            <Card className="gap-4 rounded-lg border-slate-200 py-5 shadow-sm">
                <CardHeader className="px-5 pb-4">
                    <div className="flex items-center gap-3">
                        <div className="flex size-9 items-center justify-center rounded-lg bg-violet-50 text-violet-700"><ShieldCheck size={19}/></div>
                        <div>
                            <CardTitle className="text-base text-slate-900">企业微信应用</CardTitle>
                            <CardDescription className="mt-1">{form.secretConfigured && !form.clearWeComAppSecret ? '已配置' : '未配置'}</CardDescription>
                        </div>
                    </div>
                </CardHeader>
                <CardContent className="grid gap-4 px-5 sm:grid-cols-2">
                    <div className="grid gap-2">
                        <label htmlFor="corp-id" className="text-sm font-medium text-slate-700">CorpID</label>
                        <Input id="corp-id" value={form.corpId} onChange={(event) => update('corpId', event.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <label htmlFor="agent-id" className="text-sm font-medium text-slate-700">AgentId</label>
                        <Input id="agent-id" type="number" min={0} value={form.agentId} onChange={(event) => update('agentId', Number(event.target.value))}/>
                    </div>
                    <div className="grid gap-2">
                        <label htmlFor="app-secret" className="text-sm font-medium text-slate-700">Secret</label>
                        <div className="flex gap-2">
                            <Input id="app-secret" type="password" autoComplete="new-password" value={form.secret}
                                   placeholder={form.secretConfigured ? '已配置，留空保持不变' : ''}
                                   onChange={(event) => update('secret', event.target.value)}/>
                            {form.secretConfigured && !form.clearWeComAppSecret && (
                                <Button variant="outline" size="icon" title="清除已保存的 Secret" aria-label="清除已保存的 Secret"
                                        onClick={() => update('clearWeComAppSecret', true)}><Trash2/></Button>
                            )}
                            {form.clearWeComAppSecret && <Button variant="outline" size="sm" onClick={() => update('clearWeComAppSecret', false)}>保留</Button>}
                        </div>
                    </div>
                    <div className="grid gap-2">
                        <label htmlFor="to-user" className="text-sm font-medium text-slate-700">接收人</label>
                        <Input id="to-user" value={form.toUser} placeholder="@all" onChange={(event) => update('toUser', event.target.value)}/>
                    </div>
                    <div className="flex items-center gap-2 sm:col-span-2">
                        <Button variant="outline" disabled={!form.secretConfigured || form.clearWeComAppSecret || testMutation.isPending}
                                onClick={() => testMutation.mutate('app')}><Send/>测试企业微信应用</Button>
                        {form.secretConfigured && !form.clearWeComAppSecret && <span className="inline-flex items-center gap-1 text-xs text-emerald-700"><Check size={14}/>Secret 已保存</span>}
                    </div>
                </CardContent>
            </Card>
        </div>
    );
}
