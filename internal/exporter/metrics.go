package exporter

import (
	"strconv"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/hub"
	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/promtext"
)

// writeStatus writes the hub's metrics; the error is the writer's, if it refused any.
func writeStatus(w *promtext.Writer, s hub.Status) error {
	gauge := func(name, help string) { w.Family(name, promtext.Gauge, help) }
	counter := func(name, help string) { w.Family(name, promtext.Counter, help) }
	down := func(scqam func(hub.SCQAMChannel) float64, ofdm func(hub.OFDMChannel) float64) {
		writeDownstream(w, s, scqam, ofdm)
	}
	up := func(atdma func(hub.ATDMAChannel) float64, ofdma func(hub.OFDMAChannel) float64) {
		writeUpstream(w, s, atdma, ofdma)
	}

	gauge("vmhub_provisioning_state", "The hub's provisioning state; 6 or more means online.")
	w.Sample(float64(s.ProvisioningState))
	gauge("vmhub_network_access", "Whether the network gives the hub access (1) or not (0).")
	w.Sample(oneIf(s.NetworkAccess))
	gauge("vmhub_info", "The hub's DOCSIS version, boot file and primary downstream channel type.")
	w.Sample(1, label("docsis_version", s.DOCSISVersion), label("boot_file", s.BootFile),
		label("primary_downstream_type", s.PrimaryDownstreamType))
	// Prometheus's base unit is bytes; the hub reports bits.
	gauge("vmhub_service_flow_max_rate_bytes_per_second", "The maximum rate of the hub's primary service flow.")
	w.Sample(float64(s.DownstreamMaxRate)/8, label("direction", "downstream"))
	w.Sample(float64(s.UpstreamMaxRate)/8, label("direction", "upstream"))

	gauge("vmhub_downstream_locked", "Whether a downstream channel is locked (1) or not (0).")
	down(func(c hub.SCQAMChannel) float64 { return oneIf(c.Locked) },
		func(c hub.OFDMChannel) float64 { return oneIf(c.Locked) })
	gauge("vmhub_downstream_power_dbmv", "The power of a downstream channel; for OFDM, of its PLC.")
	down(func(c hub.SCQAMChannel) float64 { return c.Power },
		func(c hub.OFDMChannel) float64 { return c.Power })
	gauge("vmhub_downstream_rxmer_db", "The receive modulation error ratio of a downstream channel.")
	down(func(c hub.SCQAMChannel) float64 { return c.RxMER },
		func(c hub.OFDMChannel) float64 { return c.RxMER })
	gauge("vmhub_downstream_snr_db", "The signal-to-noise ratio of an SC-QAM downstream channel.")
	down(func(c hub.SCQAMChannel) float64 { return c.SNR }, nil)
	gauge("vmhub_downstream_frequency_hertz", "The centre frequency of an SC-QAM downstream channel.")
	down(func(c hub.SCQAMChannel) float64 { return c.Frequency }, nil)
	counter("vmhub_downstream_corrected_total", "Codewords a downstream channel received with errors it corrected.")
	down(func(c hub.SCQAMChannel) float64 { return float64(c.Corrected) },
		func(c hub.OFDMChannel) float64 { return float64(c.Corrected) })
	counter("vmhub_downstream_uncorrected_total", "Codewords a downstream channel received with errors it couldn't correct.")
	down(func(c hub.SCQAMChannel) float64 { return float64(c.Uncorrected) },
		func(c hub.OFDMChannel) float64 { return float64(c.Uncorrected) })

	gauge("vmhub_upstream_power_dbmv", "The transmit power of an upstream channel.")
	up(func(c hub.ATDMAChannel) float64 { return c.Power },
		func(c hub.OFDMAChannel) float64 { return c.Power })
	gauge("vmhub_upstream_frequency_hertz", "The centre frequency of an ATDMA upstream channel.")
	up(func(c hub.ATDMAChannel) float64 { return c.Frequency }, nil)
	// The DOCSIS ranging timers; OFDMA channels report only T3 and T4.
	counter("vmhub_upstream_t1_timeouts_total", "T1 timeouts on an upstream channel: no channel descriptor arrived.")
	up(func(c hub.ATDMAChannel) float64 { return float64(c.T1Timeouts) }, nil)
	counter("vmhub_upstream_t2_timeouts_total", "T2 timeouts on an upstream channel: no broadcast ranging opportunity arrived.")
	up(func(c hub.ATDMAChannel) float64 { return float64(c.T2Timeouts) }, nil)
	counter("vmhub_upstream_t3_timeouts_total", "T3 timeouts on an upstream channel: no ranging response arrived.")
	up(func(c hub.ATDMAChannel) float64 { return float64(c.T3Timeouts) },
		func(c hub.OFDMAChannel) float64 { return float64(c.T3Timeouts) })
	counter("vmhub_upstream_t4_timeouts_total", "T4 timeouts on an upstream channel: no unicast ranging opportunity arrived.")
	up(func(c hub.ATDMAChannel) float64 { return float64(c.T4Timeouts) },
		func(c hub.OFDMAChannel) float64 { return float64(c.T4Timeouts) })

	gauge("vmhub_channel_info", "A channel's modulation, so a drop to a lower profile shows.")
	for _, c := range s.SCQAM {
		w.Sample(1, channelInfo("downstream", c.ID, "scqam", c.Modulation)...)
	}
	for _, c := range s.OFDM {
		w.Sample(1, channelInfo("downstream", c.ID, "ofdm", c.Modulation)...)
	}
	for _, c := range s.ATDMA {
		w.Sample(1, channelInfo("upstream", c.ID, "atdma", c.Modulation)...)
	}
	for _, c := range s.OFDMA {
		w.Sample(1, channelInfo("upstream", c.ID, "ofdma", c.Modulation)...)
	}

	return w.Err()
}

// writeDownstream writes a sample per downstream channel; a nil value skips that type.
func writeDownstream(w *promtext.Writer, s hub.Status, scqam func(hub.SCQAMChannel) float64, ofdm func(hub.OFDMChannel) float64) {
	if scqam != nil {
		for _, c := range s.SCQAM {
			w.Sample(scqam(c), channel(c.ID, "scqam")...)
		}
	}
	if ofdm != nil {
		for _, c := range s.OFDM {
			w.Sample(ofdm(c), channel(c.ID, "ofdm")...)
		}
	}
}

// writeUpstream writes a sample per upstream channel; a nil value skips that type.
func writeUpstream(w *promtext.Writer, s hub.Status, atdma func(hub.ATDMAChannel) float64, ofdma func(hub.OFDMAChannel) float64) {
	if atdma != nil {
		for _, c := range s.ATDMA {
			w.Sample(atdma(c), channel(c.ID, "atdma")...)
		}
	}
	if ofdma != nil {
		for _, c := range s.OFDMA {
			w.Sample(ofdma(c), channel(c.ID, "ofdma")...)
		}
	}
}

func label(name, value string) promtext.Label {
	return promtext.Label{Name: name, Value: value}
}

func channel(id int, typ string) []promtext.Label {
	return []promtext.Label{label("channel_id", strconv.Itoa(id)), label("type", typ)}
}

func channelInfo(direction string, id int, typ, modulation string) []promtext.Label {
	return []promtext.Label{
		label("direction", direction), label("channel_id", strconv.Itoa(id)),
		label("type", typ), label("modulation", modulation),
	}
}

func oneIf(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
