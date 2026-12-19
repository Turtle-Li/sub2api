import type { Theme } from 'vitepress'
import DefaultTheme from 'vitepress/theme'
import Layout from './Layout.vue'
import DocsHome from './components/DocsHome.vue'
import LiveCatalogTable from './components/LiveCatalogTable.vue'
import LiveCliInstall from './components/LiveCliInstall.vue'
import DocCardGrid from './components/DocCardGrid.vue'
import StepList from './components/StepList.vue'
import './custom.css'

export default {
  extends: DefaultTheme,
  Layout,
  enhanceApp({ app }) {
    app.component('DocsHome', DocsHome)
    app.component('LiveCatalogTable', LiveCatalogTable)
    app.component('LiveCliInstall', LiveCliInstall)
    app.component('DocCardGrid', DocCardGrid)
    app.component('StepList', StepList)
  },
} satisfies Theme
