import {Radio, Signal, Smartphone, WifiOff} from 'lucide-react';
import {useQuery} from '@tanstack/react-query';
import {getStatuses} from '@/api/serial';
import type {ManagedDeviceStatus} from '@/api/types';

function signalText(device: ManagedDeviceStatus) {
    const mobile = device.status?.mobile;
    if (!device.status?.connected) return '设备离线';
    if (!mobile?.sim_ready) return 'SIM 未就绪';
    if (!mobile.is_registered) return '未注册网络';
    return `${mobile.operator || '已注册网络'}${mobile.csq ? ` · CSQ ${mobile.csq}` : ''}`;
}

export function DeviceStatusStrip() {
    const {data: devices = [], isLoading} = useQuery({
        queryKey: ['serialDevices'],
        queryFn: getStatuses,
        refetchInterval: 10000,
    });

    if (isLoading && devices.length === 0) {
        return <div className="h-20 animate-pulse border-b border-slate-200 bg-white"/>;
    }

    return (
        <section aria-label="SIM 设备状态" className="border-b border-slate-200 bg-white">
            <div className="mx-auto grid max-w-7xl gap-2 px-4 py-3 sm:px-6 lg:grid-cols-[auto_minmax(0,1fr)] lg:items-center lg:px-8">
                <div className="flex items-center gap-2 text-sm font-semibold text-slate-800">
                    <Radio className="size-4 text-blue-600"/>
                    SIM 状态
                </div>
                <div className="grid gap-2 sm:grid-cols-2">
                    {devices.map((device) => {
                        const status = device.status;
                        const online = Boolean(status?.connected);
                        const networkReady = Boolean(status?.mobile?.sim_ready && status.mobile.is_registered);
                        return (
                            <div key={device.id} className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-3 border border-slate-200 bg-slate-50 px-3 py-2">
                                <div className={`flex size-8 items-center justify-center ${online ? 'bg-emerald-100 text-emerald-700' : 'bg-rose-100 text-rose-700'}`}>
                                    {online ? <Smartphone className="size-4"/> : <WifiOff className="size-4"/>}
                                </div>
                                <div className="min-w-0">
                                    <div className="truncate text-sm font-semibold text-slate-900">{device.name}</div>
                                    <div className="truncate text-xs text-slate-500">{signalText(device)}</div>
                                </div>
                                <div className={`flex items-center gap-1 text-xs font-medium ${online && networkReady ? 'text-emerald-700' : 'text-rose-700'}`}>
                                    <span className={`size-2 rounded-full ${online && networkReady ? 'bg-emerald-500' : 'bg-rose-500'}`}/>
                                    <Signal className="size-3"/>
                                </div>
                            </div>
                        );
                    })}
                </div>
            </div>
        </section>
    );
}
