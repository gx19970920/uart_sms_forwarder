import {lazy, Suspense} from 'react';
import {BrowserRouter, Navigate, Route, Routes} from 'react-router-dom';
import {QueryProvider} from './providers/QueryProvider';
import {ProtectedRoute} from './components/ProtectedRoute';
import {ErrorBoundary} from './components/ErrorBoundary';
import Layout from './components/Layout';
import {Toaster} from "@/components/ui/sonner.tsx";

const Login = lazy(() => import('./pages/Login'));
const OIDCCallback = lazy(() => import('./pages/OIDCCallback'));
const Dashboard = lazy(() => import('./pages/Dashboard'));
const Messages = lazy(() => import('./pages/Messages'));
const SerialControl = lazy(() => import('./pages/SerialControl'));
const NotificationChannels = lazy(() => import('./pages/NotificationChannels'));
const ScheduledTasksConfig = lazy(() => import('./pages/ScheduledTasksConfig'));
const CallRecordings = lazy(() => import('./pages/CallRecordings'));
const DeviceAlertsConfig = lazy(() => import('./pages/DeviceAlertsConfig'));

function PageFallback() {
    return (
        <div className="flex justify-center items-center py-20">
            <div className="animate-spin rounded-full h-8 w-8 border-b-2 border-blue-600"/>
        </div>
    );
}

function App() {
    return (
        <ErrorBoundary>
            <QueryProvider>
                <BrowserRouter>
                    <Suspense fallback={<PageFallback/>}>
                        <Routes>
                            {/* 公开路由 */}
                            <Route path="/login" element={<Login/>}/>
                            <Route path="/oidc/callback" element={<OIDCCallback/>}/>

                            {/* 受保护的路由 */}
                            <Route
                                path="/"
                                element={
                                    <ProtectedRoute>
                                        <Layout/>
                                    </ProtectedRoute>
                                }
                            >
                                <Route index element={<Dashboard/>}/>
                                <Route path="messages" element={<Messages/>}/>
                                <Route path="serial" element={<SerialControl/>}/>
                                <Route path="notifications" element={<NotificationChannels/>}/>
                                <Route path="device-alerts" element={<DeviceAlertsConfig/>}/>
                                <Route path="scheduled-tasks" element={<ScheduledTasksConfig/>}/>
                                <Route path="call-recordings" element={<CallRecordings/>}/>
                            </Route>

                            <Route path="*" element={<Navigate to="/" replace/>}/>
                        </Routes>
                    </Suspense>
                </BrowserRouter>

                <Toaster/>
            </QueryProvider>
        </ErrorBoundary>
    );
}

export default App;
