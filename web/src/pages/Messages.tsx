import {useEffect, useMemo, useRef, useState} from 'react';
import {ChevronLeft, MessageSquare, MoreVertical, RefreshCw, Search, Send, Trash2, X} from 'lucide-react';
import {toast} from 'sonner';
import {useMutation, useQuery, useQueryClient} from '@tanstack/react-query';
import {clearMessages, deleteConversation, deleteMessage, getConversationMessages, getConversations} from '@/api/messages';
import {getStatuses, sendSMS} from '@/api/serial';
import type {Conversation, TextMessage} from '@/api/types';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger} from '@/components/ui/dropdown-menu';

const conversationKey = (conversation: Conversation) => `${conversation.deviceId || 'legacy'}:${conversation.peer}`;

function displayDevice(message: TextMessage, conversation?: Conversation) {
    return message.deviceName || conversation?.deviceName || '默认设备';
}

function formatTime(timestamp: number) {
    return new Date(timestamp).toLocaleString('zh-CN', {month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit'});
}

export default function Messages() {
    const queryClient = useQueryClient();
    const messagesEndRef = useRef<HTMLDivElement>(null);
    const [selectedKey, setSelectedKey] = useState('');
    const [searchQuery, setSearchQuery] = useState('');
    const [inputText, setInputText] = useState('');
    const [sendingDeviceId, setSendingDeviceId] = useState('');

    const conversationsQuery = useQuery({queryKey: ['conversations'], queryFn: getConversations, refetchInterval: 5000});
    const devicesQuery = useQuery({queryKey: ['serialDevices'], queryFn: getStatuses, refetchInterval: 10000});
    const conversations = conversationsQuery.data ?? [];
    const devices = devicesQuery.data ?? [];
    const activeConversation = conversations.find((conversation) => conversationKey(conversation) === selectedKey);
    const activeDeviceId = sendingDeviceId || activeConversation?.deviceId || devices[0]?.id || '';

    const currentMessagesQuery = useQuery({
        queryKey: ['conversation-messages', activeConversation?.peer, activeConversation?.deviceId],
        queryFn: () => getConversationMessages(activeConversation!.peer, activeConversation!.deviceId || undefined),
        enabled: Boolean(activeConversation),
        refetchInterval: 5000,
    });
    const currentMessages = currentMessagesQuery.data ?? [];

    const filteredConversations = useMemo(() => conversations.filter((conversation) => {
        const term = searchQuery.trim().toLowerCase();
        return !term || (conversation.peer || '').toLowerCase().includes(term) || (conversation.deviceName || '').toLowerCase().includes(term) || (conversation.lastMessage?.content || '').toLowerCase().includes(term);
    }), [conversations, searchQuery]);

    useEffect(() => {
        if (!selectedKey && conversations[0]) setSelectedKey(conversationKey(conversations[0]));
        if (selectedKey && !conversations.some((conversation) => conversationKey(conversation) === selectedKey)) setSelectedKey(conversations[0] ? conversationKey(conversations[0]) : '');
    }, [conversations, selectedKey]);

    useEffect(() => {
        if (activeConversation?.deviceId) setSendingDeviceId(activeConversation.deviceId);
    }, [activeConversation?.deviceId]);

    useEffect(() => {
        messagesEndRef.current?.scrollIntoView({behavior: 'smooth'});
    }, [selectedKey, currentMessages.length]);

    const invalidateMessages = () => {
        void queryClient.invalidateQueries({queryKey: ['conversations']});
        void queryClient.invalidateQueries({queryKey: ['conversation-messages']});
        void queryClient.invalidateQueries({queryKey: ['messageStats']});
    };

    const sendMutation = useMutation({
        mutationFn: () => sendSMS({deviceId: activeDeviceId, to: activeConversation!.peer, content: inputText.trim()}),
        onSuccess: () => {
            setInputText('');
            toast.success(`已通过 ${devices.find((device) => device.id === activeDeviceId)?.name || activeDeviceId} 发送`);
            invalidateMessages();
        },
        onError: () => toast.error('短信发送失败'),
    });
    const deleteMessageMutation = useMutation({
        mutationFn: deleteMessage,
        onSuccess: invalidateMessages,
        onError: () => toast.error('删除短信失败'),
    });
    const deleteConversationMutation = useMutation({
        mutationFn: () => deleteConversation(activeConversation!.peer, activeConversation!.deviceId || undefined),
        onSuccess: () => {
            toast.success('当前 SIM 会话已删除');
            setSelectedKey('');
            invalidateMessages();
        },
        onError: () => toast.error('删除会话失败'),
    });
    const clearMutation = useMutation({
        mutationFn: clearMessages,
        onSuccess: () => {
            setSelectedKey('');
            toast.success('全部短信已清空');
            invalidateMessages();
        },
        onError: () => toast.error('清空短信失败'),
    });

    const chooseConversation = (conversation: Conversation) => {
        setSelectedKey(conversationKey(conversation));
        if (conversation.deviceId) setSendingDeviceId(conversation.deviceId);
    };

    return (
        <div className="flex h-[calc(100vh-17rem)] min-h-[580px] flex-col">
            <div className="mb-4 flex flex-col gap-3 border-b border-slate-200 pb-4 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h1 className="text-2xl font-bold text-slate-950">短信记录</h1>
                    <p className="mt-1 text-sm text-slate-500">会话按 SIM 卡和联系人分别保存</p>
                </div>
                <div className="flex gap-2">
                    <Button variant="outline" size="sm" onClick={() => void conversationsQuery.refetch()}><RefreshCw className="size-4"/>刷新</Button>
                    <Button variant="outline" size="sm" className="text-rose-700 hover:bg-rose-50" onClick={() => confirm('确定清空两张 SIM 卡的全部短信吗？') && clearMutation.mutate()}><Trash2 className="size-4"/>清空全部</Button>
                </div>
            </div>

            <div className="flex min-h-0 flex-1 overflow-hidden border border-slate-200 bg-white shadow-sm">
                <aside className={`${activeConversation ? 'hidden md:flex' : 'flex'} w-full shrink-0 flex-col border-r border-slate-200 md:w-80`}>
                    <div className="border-b border-slate-100 p-3">
                        <div className="relative"><Search className="absolute left-3 top-2.5 size-4 text-slate-400"/><Input value={searchQuery} onChange={(event) => setSearchQuery(event.target.value)} className="h-9 pl-9" placeholder="搜索号码、内容或 SIM"/></div>
                    </div>
                    <div className="min-h-0 flex-1 overflow-y-auto">
                        {filteredConversations.map((conversation) => {
                            const selected = conversationKey(conversation) === selectedKey;
                            return <button key={conversationKey(conversation)} onClick={() => chooseConversation(conversation)} className={`w-full border-b border-slate-100 px-4 py-3 text-left ${selected ? 'bg-blue-50' : 'hover:bg-slate-50'}`}>
                                <div className="flex items-start justify-between gap-2"><span className="font-medium text-slate-900">{conversation.peer}</span><span className="shrink-0 text-[11px] text-slate-400">{formatTime(conversation.lastMessage.createdAt)}</span></div>
                                <div className="mt-1 truncate text-sm text-slate-500">{conversation.lastMessage.content}</div>
                                <span className="mt-2 inline-flex border border-blue-200 bg-blue-50 px-1.5 py-0.5 text-[11px] font-medium text-blue-700">{conversation.deviceName || '默认设备'}</span>
                            </button>;
                        })}
                        {filteredConversations.length === 0 && <div className="p-6 text-center text-sm text-slate-400">没有匹配的短信会话</div>}
                    </div>
                </aside>

                <section className={`${activeConversation ? 'flex' : 'hidden md:flex'} min-w-0 flex-1 flex-col bg-slate-50/50`}>
                    {activeConversation ? <>
                        <header className="flex min-h-16 items-center justify-between border-b border-slate-200 bg-white px-4">
                            <div className="flex min-w-0 items-center gap-3"><Button variant="ghost" size="icon" className="md:hidden" onClick={() => setSelectedKey('')}><ChevronLeft/></Button><div className="min-w-0"><h2 className="truncate font-semibold text-slate-950">{activeConversation.peer}</h2><p className="text-xs text-blue-700">{activeConversation.deviceName || '默认设备'} · {activeConversation.messageCount} 条短信</p></div></div>
                            <DropdownMenu><DropdownMenuTrigger asChild><Button variant="ghost" size="icon"><MoreVertical/></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem className="text-rose-700" onClick={() => confirm(`删除 ${activeConversation.deviceName || '当前'} SIM 的此会话？`) && deleteConversationMutation.mutate()}><Trash2 className="mr-2 size-4"/>删除当前卡会话</DropdownMenuItem></DropdownMenuContent></DropdownMenu>
                        </header>
                        <div className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4 sm:p-6">
                            {currentMessages.map((message) => <div key={message.id} className={`group flex ${message.type === 'outgoing' ? 'justify-end' : 'justify-start'}`}><div className={`relative max-w-[80%] ${message.type === 'outgoing' ? 'bg-blue-600 text-white' : 'border border-slate-200 bg-white text-slate-900'} px-4 py-3 text-sm shadow-sm`}><div className={`mb-1 text-[11px] ${message.type === 'outgoing' ? 'text-blue-100' : 'text-blue-700'}`}>{displayDevice(message, activeConversation)}</div><p className="break-words">{message.content}</p><button aria-label="删除短信" title="删除短信" onClick={() => confirm('确定删除这条短信吗？') && deleteMessageMutation.mutate(message.id)} className={`absolute -top-2 ${message.type === 'outgoing' ? '-left-2' : '-right-2'} hidden rounded-full bg-rose-600 p-1 text-white group-hover:block`}><X className="size-3"/></button><div className={`mt-2 text-[10px] ${message.type === 'outgoing' ? 'text-blue-100' : 'text-slate-400'}`}>{formatTime(message.createdAt)}{message.type === 'outgoing' && ` · ${message.status}`}</div></div></div>)}
                            <div ref={messagesEndRef}/>
                        </div>
                        <form className="border-t border-slate-200 bg-white p-3" onSubmit={(event) => {event.preventDefault(); if (!inputText.trim()) return; if (!activeDeviceId) { toast.error('请选择发送短信的 SIM 卡'); return; } sendMutation.mutate();}}>
                            <div className="mb-2 flex items-center gap-2"><span className="shrink-0 text-xs font-medium text-slate-600">发送 SIM</span><Select value={activeDeviceId} onValueChange={setSendingDeviceId}><SelectTrigger className="h-8 max-w-48"><SelectValue placeholder="选择 SIM"/></SelectTrigger><SelectContent>{devices.map((device) => <SelectItem key={device.id} value={device.id}>{device.name} {device.status?.connected ? '在线' : '离线'}</SelectItem>)}</SelectContent></Select></div>
                            <div className="flex gap-2"><Input value={inputText} onChange={(event) => setInputText(event.target.value)} disabled={sendMutation.isPending} placeholder="输入短信内容"/><Button type="submit" disabled={sendMutation.isPending || !inputText.trim()}><Send className="size-4"/>发送</Button></div>
                        </form>
                    </> : <div className="flex flex-1 flex-col items-center justify-center text-slate-400"><MessageSquare className="mb-3 size-10"/><p className="text-sm">选择一条短信会话</p></div>}
                </section>
            </div>
        </div>
    );
}
