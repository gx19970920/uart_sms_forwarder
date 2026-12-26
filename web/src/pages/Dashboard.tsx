import {Globe2, MessageSquare, Radio, Signal, Smartphone, WifiOff} from 'lucide-react';
import {useQuery} from '@tanstack/react-query';
import {getStats} from '@/api/messages';
import {getStatuses} from '@/api/serial';
import {StatCard} from '@/components/StatsCard';

function networkLabel(connected: boolean, ready: boolean) {
    if (!connected) return '设备离线';
    return ready ? '网络已就绪' : '移动网络异常';
}

export default function Dashboard() {
    const statsQuery = useQuery({queryKey: ['messageStats'], queryFn: getStats, refetchInterval: 30000});
    const devicesQuery = useQuery({queryKey: ['serialDevices'], queryFn: getStatuses, refetchInterval: 10000});
    const devices = devicesQuery.data ?? [];

    return (
        <div className="space-y-6 pb-8">
            <div className="flex items-center justify-between gap-3 border-b border-slate-200 pb-4">
                <div>
                    <h1 className="text-2xl font-bold text-slate-950">统计面板</h1>
                    <p className="mt-1 text-sm text-slate-500">两张 SIM 卡的独立状态与汇总短信数据</p>
                </div>
                <div className="inline-flex items-center gap-2 text-sm font-medium text-slate-600">
                    <Radio className="size-4 text-blue-600"/>
                    {devices.length} 张 SIM
                </div>
            </div>

            <section aria-labelledby="device-overview-title">
                <h2 id="device-overview-title" className="mb-3 text-base font-semibold text-slate-900">SIM 设备概览</h2>
                <div className="grid gap-4 md:grid-cols-2">
                    {devices.map((device) => {
                        const status = device.status;
                        const mobile = status?.mobile;
                        const connected = Boolean(status?.connected);
                        const networkReady = Boolean(mobile?.sim_ready && mobile.is_registered);
                        return (
                            <article key={device.id} className="border border-slate-200 bg-white p-5 shadow-sm">
                                <div className="flex items-start justify-between gap-4">
                                    <div className="flex items-center gap-3">
                                        <div className={`flex size-10 items-center justify-center ${connected ? 'bg-emerald-100 text-emerald-700' : 'bg-rose-100 text-rose-700'}`}>
                                            {connected ? <Smartphone className="size-5"/> : <WifiOff className="size-5"/>}
                                        </div>
                                        <div>
                                            <h3 className="font-semibold text-slate-950">{device.name}</h3>
                                            <p className="mt-0.5 font-mono text-xs text-slate-500">{device.id}</p>
                                        </div>
                                    </div>
                                    <span className={`inline-flex items-center gap-1 text-sm font-medium ${connected && networkReady ? 'text-emerald-700' : 'text-rose-700'}`}>
                                        <span className={`size-2 rounded-full ${connected && networkReady ? 'bg-emerald-500' : 'bg-rose-500'}`}/>
                                        {networkLabel(connected, networkReady)}
                                    </span>
                                </div>
                                <dl className="mt-5 grid grid-cols-2 gap-x-5 gap-y-4 border-t border-slate-100 pt-4 text-sm">
                                    <div><dt className="text-slate-500">运营商</dt><dd className="mt-1 font-medium text-slate-900">{mobile?.operator || '-'}</dd></div>
                                    <div><dt className="text-slate-500">号码</dt><dd className="mt-1 font-medium text-slate-900">{mobile?.number || '未获取'}{mobile?.number_source === 'configured' ? '（配置）' : ''}</dd></div>
                                    <div><dt className="text-slate-500">SIM</dt><dd className="mt-1 font-medium text-slate-900">{mobile?.sim_ready ? '已就绪' : '未就绪'}</dd></div>
                                    <div><dt className="text-slate-500">信号</dt><dd className="mt-1 font-medium text-slate-900">{mobile?.csq ?? mobile?.signal_level ?? '-'} {mobile?.signal_desc ? `· ${mobile.signal_desc}` : ''}</dd></div>
                                </dl>
                            </article>
                        );
                    })}
                </div>
            </section>

            <section aria-labelledby="message-overview-title">
                <h2 id="message-overview-title" className="mb-3 text-base font-semibold text-slate-900">短信汇总</h2>
                <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                    <StatCard label="全部短信" value={statsQuery.data?.totalCount ?? 0} icon={MessageSquare} colorClass="bg-blue-100 text-blue-700"/>
                    <StatCard label="今日短信" value={statsQuery.data?.todayCount ?? 0} icon={Signal} colorClass="bg-emerald-100 text-emerald-700"/>
                    <StatCard label="接收短信" value={statsQuery.data?.incomingCount ?? 0} icon={Globe2} colorClass="bg-cyan-100 text-cyan-700"/>
                    <StatCard label="发送短信" value={statsQuery.data?.outgoingCount ?? 0} icon={MessageSquare} colorClass="bg-amber-100 text-amber-700"/>
                </div>
            </section>
        </div>
    );
}
