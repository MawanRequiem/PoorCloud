import React from 'react'
import {createRoot} from 'react-dom/client'
import {MotionConfig} from 'framer-motion'
import './index.css'
import App from './App'
import { LangProvider } from './i18n'
import { ThemeProvider } from './theme'

const container = document.getElementById('root')

const root = createRoot(container!)

root.render(
    <React.StrictMode>
        <MotionConfig reducedMotion="user">
            <ThemeProvider>
                <LangProvider>
                    <App/>
                </LangProvider>
            </ThemeProvider>
        </MotionConfig>
    </React.StrictMode>
)
