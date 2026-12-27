package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func seedanceTestRegistry(t *testing.T, ids ...string) *registrySnapshot {
	t.Helper()
	p := seedRegistry()
	for _, id := range ids {
		m := compiledSeed.models[CCVideoModel]
		m.ID, m.Label, m.Resolutions = id, id, []string{"480p"}
		m.DisplayPriority = map[string]int{"seedance-2.6": 9, "seedance-2.6-jm": 8, "seedance-2.6-flash": 49}[id]
		sku := compiledSeed.skus[CCVideoModel][0]
		sku.ID, sku.LogicalModel = "cc-sd"+strings.TrimPrefix(id, "seedance-")+"-480", id
		p.Models = append(p.Models, m)
		p.SKUs = append(p.SKUs, sku)
	}
	r, err := compileRegistry("test-seedance", 2, p)
	require.NoError(t, err)
	return r
}

func TestVideoRegistryCatalogueOrder(t *testing.T) {
	r := seedanceTestRegistry(t, "seedance-2.6-jm", "seedance-2.6-flash", "seedance-2.6", "seedance-2.7")
	want := []string{"seedance-2.7", "seedance-2.6", "seedance-2.6-flash", "seedance-2.6-jm", CCVideoModel, CCVideoFlashModel, CCVideoPortraitModel, CCVideo20Model, CCVideo20FastModel, CCVideo20MiniModel, CCVideoKling45Model, CCVideoKling45RefModel, GoodPutH3Model, MuseVideoModel, KlingVideoModel, GoodPutWanVideoModel, GoodPutWanVideoPrimeModel, GoodPutWan27I2VModel, GoodPutWan27R2VModel, GoodPutWan27T2VModel}
	want = append(want, digitalHumanModelOrder...)
	require.Equal(t, want, r.catalogue)
	for i, id := range want[:5] {
		require.Equal(t, i+1, r.studioModel(id).DisplayPriority)
	}
	previous := activeRegistry.Swap(r)
	defer activeRegistry.Store(previous)
	require.Equal(t, want, videoPriority())
	require.Equal(t, "seedance-2.6", selectDefaultCapabilityModel([]CreativeCapabilityModel{{ID: CCVideoModel, Delegable: true}, {ID: "seedance-2.6", Delegable: true}}, videoPriority()))
	require.Equal(t, "47e087472396ce86ea2bf3cda40d37857f8c93fa2409b0cfb80f945c857f7142", ccHash(seedRegistry()))
}

func TestVideoModelNumericOrderAndVariants(t *testing.T) {
	want := strings.Fields("seedance-3.0 seedance-2.10.1 seedance-2.10 seedance-2.6 seedance-2.6-prime seedance-2.6-pro seedance-2.6-flash seedance-2.6-portrait seedance-2.6-jm seedance-2.6-ref seedance-2.6-fast seedance-2.6-lite seedance-2.6-mini seedance-2.6-a seedance-2.6-z kling-5.0 kling-4.5 kling-4.5-ref happywan-1.1 happywan-1.0 happywan-1.0-prime wan/wan3.0-video wan/wan3.0-video-prime wan/wan2.7-r2v other echo pulse")
	got := slices.Clone(want)
	slices.Reverse(got)
	sortVideoModels(got, compiledSeed, func(id *string) string { return *id })
	require.Equal(t, want, got)
}

func TestVideoRegistryBootstrapBytes(t *testing.T) {
	require.Equal(t, "47e087472396ce86ea2bf3cda40d37857f8c93fa2409b0cfb80f945c857f7142", ccHash(seedRegistry()))
	require.Equal(t, "49c44645e6353e577a90dcc9a000a6315a6b10de2a309587846b01a8a957442b", ccHash(compiledSeed.payload))
}
