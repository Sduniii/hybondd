{#
 # Copyright (C) 2026 Telekom5GHybrid contributors
 # All rights reserved.
 #}

<style>
.hyb-card {
    background: var(--panel-bg, #f9fafb);
    border: 1px solid rgba(128, 128, 128, 0.2);
    border-radius: 4px;
    padding: 12px 14px;
    margin-bottom: 12px;
}
.hyb-kv {
    display: flex;
    justify-content: space-between;
    padding: 4px 0;
    border-bottom: 1px dashed rgba(128, 128, 128, 0.15);
}
.hyb-kv:last-child { border-bottom: none; }
.hyb-badge-good { background-color: #2e7d32; color: #fff; padding: 2px 8px; border-radius: 3px; }
.hyb-badge-fair { background-color: #ef6c00; color: #fff; padding: 2px 8px; border-radius: 3px; }
.hyb-badge-poor { background-color: #c62828; color: #fff; padding: 2px 8px; border-radius: 3px; }
</style>

<script>
$(document).ready(function() {
    let alignTimer = null;
    let peakSinr = null;
    let peakRsrp = null;

    function fmtMB(bytes) {
        if (!bytes) return '0.0 MB';
        return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
    }

    function gradeBadge(grade) {
        if (grade === 'good') return '<span class="hyb-badge-good">Gut</span>';
        if (grade === 'fair') return '<span class="hyb-badge-fair">Mittel</span>';
        if (grade === 'poor') return '<span class="hyb-badge-poor">Schwach</span>';
        return '<span class="label label-default">-</span>';
    }

    function renderReceiver(rx) {
        if (!rx || !rx.reachable) {
            $('#hyb_rx_status').html('<span class="text-danger">Nicht erreichbar' + (rx && rx.error ? ' (' + rx.error + ')' : '') + '</span>');
            return;
        }
        $('#hyb_rx_status').html('<span class="text-success">' + (rx.model_name || '5G-Empfänger') + ' (' + (rx.operator || '-') + ', ' + (rx.cellular_usage || '-') + ')</span>');
        $('#hyb_rx_4g').text((rx.band_4g || '-') + ' | RSRP ' + (rx.rsrp_4g || '-') + ' dBm | RSRQ ' + (rx.rsrq_4g || '-') + ' dB | SINR ' + (rx.sinr_4g || '-') + ' dB | CQI ' + (rx.cqi_4g || '-') + ' | Rank ' + (rx.rank_4g || '-'));
        $('#hyb_rx_5g').html((rx.band_5g || '-') + ' (ARFCN ' + (rx.nr_arfcn || '-') + ') | SSB-RSRP ' + (rx.rsrp_5g || '-') + ' dBm | SSB-RSRQ ' + (rx.rsrq_5g || '-') + ' dB | <strong>SSB-SINR ' + (rx.sinr_5g || '-') + ' dB</strong> | CQI ' + (rx.cqi_5g || '-') + ' | Rank ' + (rx.rank_5g || '-') + ' &nbsp;' + gradeBadge(rx.signal_grade_5g));

        const sinrVal = parseFloat(rx.sinr_5g);
        const rsrpVal = parseFloat(rx.rsrp_5g);
        if (!isNaN(sinrVal) && (peakSinr === null || sinrVal > peakSinr)) peakSinr = sinrVal;
        if (!isNaN(rsrpVal) && (peakRsrp === null || rsrpVal > peakRsrp)) peakRsrp = rsrpVal;
        $('#hyb_rx_peak').text(
            'Peak SSB-SINR: ' + (peakSinr !== null ? peakSinr.toFixed(1) + ' dB' : '-') +
            ' | Peak SSB-RSRP: ' + (peakRsrp !== null ? peakRsrp.toFixed(1) + ' dBm' : '-')
        );
    }

    function refreshLiveStatus() {
        ajaxGet('/api/hybondd/service/liveStatus', {}, function(data) {
            updateServiceControlUI('hybondd');
            if (!data || !data.running) {
                $('#hyb_state').html('<span class="hyb-badge-poor">gestoppt</span>');
                $('#hyb_mode').text('-');
                $('#hyb_upstream_policy').text('-');
                $('#hyb_session').text('-');
                $('#hyb_ipv4').text('-');
                $('#hyb_prefix6').text('-');
                $('#hyb_legs_body').html('<tr><td colspan="7" class="text-muted">hybondd läuft aktuell nicht.</td></tr>');
                return;
            }

            const stateCls = data.state === 'running' ? 'hyb-badge-good' : 'hyb-badge-fair';
            $('#hyb_state').html('<span class="' + stateCls + '">' + data.state + '</span>');
            $('#hyb_mode').html('<strong>' + (data.mode || '-') + '</strong>');
            $('#hyb_upstream_policy').text(data.upstream_policy || 'dsl-first');
            $('#hyb_session').text((data.session_id || '-') + ' (' + (data.tun_interface || 'hyb0') + ')');
            $('#hyb_ipv4').text(data.assigned_ipv4 || '-');
            $('#hyb_prefix6').text(data.assigned_prefix6 || '-');

            $('#btnModeBonding').prop('disabled', data.mode === 'bonding');
            $('#btnMode5G').prop('disabled', data.mode === '5g-only');
            $('#btnUpDSLFirst').prop('disabled', (data.upstream_policy || 'dsl-first') === 'dsl-first');
            $('#btnUp5GFirst').prop('disabled', data.upstream_policy === '5g-first');

            const lte = data.lte || {};
            const dsl = data.dsl || {};
            const totalRx = (lte.rx_bytes || 0) + (dsl.rx_bytes || 0);
            const lteShare = totalRx > 0 ? ((lte.rx_bytes || 0) * 100 / totalRx).toFixed(1) + ' %' : '-';
            const dslShare = totalRx > 0 ? ((dsl.rx_bytes || 0) * 100 / totalRx).toFixed(1) + ' %' : '-';

            const rows = [
                '<tr>' +
                    '<td><strong>5G / LTE</strong> (' + (lte.interface || '-') + ')</td>' +
                    '<td>' + (lte.connected ? '<span class="text-success">Verbunden</span>' : '<span class="text-danger">Getrennt</span>') + '</td>' +
                    '<td>' + (lte.last_rtt_ms !== undefined ? lte.last_rtt_ms + ' ms' : '-') + '</td>' +
                    '<td>' + (lte.missed_hellos || 0) + '</td>' +
                    '<td>' + (lte.tx_packets || 0) + ' (' + fmtMB(lte.tx_bytes) + ')</td>' +
                    '<td>' + (lte.rx_packets || 0) + ' (' + fmtMB(lte.rx_bytes) + ')</td>' +
                    '<td>' + lteShare + '</td>' +
                '</tr>',
                '<tr>' +
                    '<td><strong>VDSL</strong> (' + (dsl.interface || '-') + ')</td>' +
                    '<td>' + (dsl.connected ? '<span class="text-success">Verbunden</span>' : '<span class="text-muted">Inaktiv</span>') + '</td>' +
                    '<td>' + (dsl.last_rtt_ms !== undefined ? dsl.last_rtt_ms + ' ms' : '-') + '</td>' +
                    '<td>' + (dsl.missed_hellos || 0) + '</td>' +
                    '<td>' + (dsl.tx_packets || 0) + ' (' + fmtMB(dsl.tx_bytes) + ')</td>' +
                    '<td>' + (dsl.rx_packets || 0) + ' (' + fmtMB(dsl.rx_bytes) + ')</td>' +
                    '<td>' + dslShare + '</td>' +
                '</tr>'
            ];
            $('#hyb_legs_body').html(rows.join(''));
            if (!alignTimer && data.receiver) {
                renderReceiver(data.receiver);
            }
        });
    }

    function pollReceiverNow() {
        ajaxGet('/api/hybondd/service/receiver', {}, function(rx) {
            renderReceiver(rx);
        });
    }

    function refreshLogs() {
        ajaxGet('/api/hybondd/service/logs', {}, function(data) {
            $('#hyb_logs_pre').text(data && data.lines ? data.lines.join('\n') : 'Keine Log-Einträge gefunden.');
        });
    }

    mapDataToFormUI({'frm_GeneralSettings': '/api/hybondd/settings/get'}).done(function() {
        formatTokenizersUI();
        $('.selectpicker').selectpicker('refresh');
        updateServiceControlUI('hybondd');
    });

    function switchLiveMode(mode) {
        $('#hyb_switch_msg').text('Schalte um auf ' + mode + '...');
        ajaxCall('/api/hybondd/service/setMode', {mode: mode}, function(data) {
            if (data && data.ok) {
                $('#hyb_switch_msg').html('<span class="text-success">Live umgeschaltet auf ' + data.mode + ' (0 ms Session-Unterbrechung).</span>');
                mapDataToFormUI({'frm_GeneralSettings': '/api/hybondd/settings/get'}).done(function() {
                    $('.selectpicker').selectpicker('refresh');
                });
                refreshLiveStatus();
            } else {
                $('#hyb_switch_msg').html('<span class="text-danger">Fehler: ' + ((data && data.error) || 'Unbekannt') + '</span>');
            }
        });
    }

    function switchUpstreamPolicy(policy) {
        $('#hyb_switch_msg').text('Setze Upstream-Policy auf ' + policy + '...');
        ajaxCall('/api/hybondd/service/setUpstreamPolicy', {upstream_policy: policy}, function(data) {
            if (data && data.ok) {
                $('#hyb_switch_msg').html('<span class="text-success">Upstream-Policy aktiv: ' + data.upstream_policy + '.</span>');
                mapDataToFormUI({'frm_GeneralSettings': '/api/hybondd/settings/get'}).done(function() {
                    $('.selectpicker').selectpicker('refresh');
                });
                refreshLiveStatus();
            } else {
                $('#hyb_switch_msg').html('<span class="text-danger">Fehler: ' + ((data && data.error) || 'Unbekannt') + '</span>');
            }
        });
    }

    $('#btnModeBonding').on('click', function() { switchLiveMode('bonding'); });
    $('#btnMode5G').on('click', function() { switchLiveMode('5g-only'); });
    $('#btnUpDSLFirst').on('click', function() { switchUpstreamPolicy('dsl-first'); });
    $('#btnUp5GFirst').on('click', function() { switchUpstreamPolicy('5g-first'); });
    $('#btnRefreshStatus').on('click', refreshLiveStatus);
    $('#btnRefreshLogs').on('click', refreshLogs);

    $('#btnToggleAlign').on('click', function() {
        if (alignTimer) {
            clearInterval(alignTimer);
            alignTimer = null;
            $(this).removeClass('btn-warning').addClass('btn-default').text('Ausrichtungsmodus (2s Live + Peak) starten');
        } else {
            peakSinr = null;
            peakRsrp = null;
            pollReceiverNow();
            alignTimer = setInterval(pollReceiverNow, 2000);
            $(this).removeClass('btn-default').addClass('btn-warning').text('Ausrichtungsmodus aktiv (stoppen)');
        }
    });

    $('#reconfigureAct').SimpleActionButton({
        onPreAction: function() {
            const dfObj = $.Deferred();
            saveFormToEndpoint('/api/hybondd/settings/set', 'frm_GeneralSettings', dfObj.resolve, true, dfObj.reject);
            return dfObj;
        },
        onAction: function(data, status) {
            if (status === 'success' && data.status === 'ok') {
                ajaxCall('/api/hybondd/service/reconfigure', {}, function(reconfigData, reconfigStatus) {
                    if (reconfigStatus === 'success' && reconfigData.status === 'ok') {
                        updateServiceControlUI('hybondd');
                        setTimeout(refreshLiveStatus, 2000);
                    }
                });
            }
        }
    });

    $('a[data-toggle="tab"]').on('shown.bs.tab', function(e) {
        if ($(e.target).attr('href') === '#tab_logs') {
            refreshLogs();
        }
    });

    refreshLiveStatus();
    setInterval(refreshLiveStatus, 5000);
});
</script>

<ul class="nav nav-tabs" data-tabs="tabs" id="maintabs">
    <li class="active"><a data-toggle="tab" href="#tab_status">{{ lang._('Status & Steuerung') }}</a></li>
    <li><a data-toggle="tab" href="#tab_settings">{{ lang._('Einstellungen') }}</a></li>
    <li><a data-toggle="tab" href="#tab_logs">{{ lang._('Logs') }}</a></li>
</ul>

<div class="tab-content content-box">
    <div id="tab_status" class="tab-pane fade in active" style="padding: 15px;">
        <div class="row">
            <div class="col-md-6">
                <div class="hyb-card">
                    <h4>Tunnel-Session</h4>
                    <div class="hyb-kv"><span>Status</span><span id="hyb_state">-</span></div>
                    <div class="hyb-kv"><span>Aktiver Modus</span><span id="hyb_mode">-</span></div>
                    <div class="hyb-kv"><span>Upstream-Policy</span><span id="hyb_upstream_policy">-</span></div>
                    <div class="hyb-kv"><span>Session / TUN</span><span id="hyb_session">-</span></div>
                    <div class="hyb-kv"><span>Zugewiesenes IPv4</span><span id="hyb_ipv4">-</span></div>
                    <div class="hyb-kv"><span>Zugewiesenes IPv6</span><span id="hyb_prefix6">-</span></div>
                </div>
            </div>
            <div class="col-md-6">
                <div class="hyb-card">
                    <h4>Live-Modus-Steuerung</h4>
                    <p class="text-muted">Schaltet zwischen dualem <strong>Bonding (VDSL + 5G)</strong> und <strong>Nur 5G</strong> um, ohne die laufende Session zu trennen.</p>
                    <button id="btnModeBonding" class="btn btn-primary" type="button"><i class="fa fa-link"></i> Bonding aktivieren</button>
                    <button id="btnMode5G" class="btn btn-info" type="button"><i class="fa fa-signal"></i> Nur 5G aktivieren</button>
                    <button id="btnRefreshStatus" class="btn btn-default pull-right" type="button"><i class="fa fa-refresh"></i></button>
                    <div style="margin-top: 8px;">
                        <button id="btnUpDSLFirst" class="btn btn-default btn-xs" type="button">Upload: DSL zuerst</button>
                        <button id="btnUp5GFirst" class="btn btn-default btn-xs" type="button">Upload: 5G zuerst</button>
                    </div>
                    <div id="hyb_switch_msg" style="margin-top: 10px;"></div>
                </div>
            </div>
        </div>

        <div class="hyb-card">
            <h4>Pfade (LTE/5G &amp; VDSL)</h4>
            <table class="table table-striped table-condensed" style="margin-bottom: 0;">
                <thead>
                    <tr>
                        <th>Pfad</th>
                        <th>Status</th>
                        <th>Hello RTT</th>
                        <th>Verpasst</th>
                        <th>TX</th>
                        <th>RX</th>
                        <th>Anteil</th>
                    </tr>
                </thead>
                <tbody id="hyb_legs_body">
                    <tr><td colspan="7" class="text-muted">Lade...</td></tr>
                </tbody>
            </table>
        </div>

        <div class="hyb-card">
            <div class="clearfix" style="margin-bottom: 8px;">
                <h4 class="pull-left" style="margin: 0;">5G-Empfänger &amp; Ausrichtungshilfe</h4>
                <button id="btnToggleAlign" class="btn btn-default btn-xs pull-right" type="button">Ausrichtungsmodus (2s Live + Peak) starten</button>
            </div>
            <div class="hyb-kv"><span>Empfänger</span><span id="hyb_rx_status">-</span></div>
            <div class="hyb-kv"><span>4G Anker</span><span id="hyb_rx_4g">-</span></div>
            <div class="hyb-kv"><span>5G Zelle</span><span id="hyb_rx_5g">-</span></div>
            <div class="hyb-kv"><span>Ausrichtungs-Peak</span><span id="hyb_rx_peak" class="text-muted">-</span></div>
        </div>
    </div>

    <div id="tab_settings" class="tab-pane fade" style="padding: 15px;">
        {{ partial("layout_partials/base_form", ['fields': general, 'id': 'frm_GeneralSettings']) }}
        <div class="col-md-12">
            <br/>
            <button class="btn btn-primary" id="reconfigureAct"
                    data-endpoint="/api/hybondd/service/reconfigure"
                    data-label="{{ lang._('Apply') }}"
                    type="button">
                {{ lang._('Apply') }}
            </button>
            <br/><br/>
        </div>
    </div>

    <div id="tab_logs" class="tab-pane fade" style="padding: 15px;">
        <button id="btnRefreshLogs" class="btn btn-default btn-sm" type="button" style="margin-bottom: 10px;">
            <i class="fa fa-refresh"></i> Aktualisieren
        </button>
        <pre id="hyb_logs_pre" style="max-height: 500px; overflow-y: auto; font-size: 12px;"></pre>
    </div>
</div>
