/*
 * Copyright (C) 2026 Telekom5GHybrid contributors
 * All rights reserved.
 */

export default class Hybondd extends BaseTableWidget {
    constructor() {
        super();
    }

    getGridOptions() {
        return {
            sizeToContent: 650
        };
    }

    getMarkup() {
        const $container = $('<div></div>');
        const $table = this.createTable('hybonddWidgetTable', {
            headerPosition: 'none'
        });
        $container.append($table);
        return $container;
    }

    async onWidgetTick() {
        const data = await this.ajaxCall('/api/hybondd/service/liveStatus');
        if (!data || !data.running) {
            this.displayError(this.translations.stopped);
            return;
        }
        this.clearError();

        const lte = data.lte || {};
        const dsl = data.dsl || {};
        const rx = data.receiver || {};
        const totalRx = (lte.rx_bytes || 0) + (dsl.rx_bytes || 0);
        const ltePct = totalRx > 0 ? ((lte.rx_bytes || 0) * 100 / totalRx).toFixed(0) + '%' : '-';
        const dslPct = totalRx > 0 ? ((dsl.rx_bytes || 0) * 100 / totalRx).toFixed(0) + '%' : '-';
        const fmtMB = (b) => b ? (b / (1024 * 1024)).toFixed(1) + ' MB' : '0 MB';

        const rows = [
            [
                `<strong>${this.translations.mode}</strong>`,
                `<a href="/ui/hybondd">${data.mode || '-'}</a> (${data.state || '-'})`
            ],
            [
                `<strong>5G / LTE</strong>`,
                `${lte.connected ? 'ON' : 'OFF'} | ${lte.last_rtt_ms ?? '-'} ms | RX ${fmtMB(lte.rx_bytes)} (${ltePct})`
            ],
            [
                `<strong>VDSL</strong>`,
                `${dsl.connected ? 'ON' : 'OFF'} | ${dsl.last_rtt_ms ?? '-'} ms | RX ${fmtMB(dsl.rx_bytes)} (${dslPct})`
            ],
            [
                `<strong>${this.translations.signal}</strong>`,
                `${rx.band_4g || '-'} (${rx.sinr_4g || '-'} dB) + ${rx.band_5g || '-'} (${rx.sinr_5g || '-'} dB / ${rx.rsrp_5g || '-'} dBm)`
            ]
        ];
        super.updateTable('hybonddWidgetTable', rows);
    }
}
