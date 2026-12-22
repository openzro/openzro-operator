package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openzrov1 "github.com/openzro/openzro-operator/api/v1"
	"github.com/openzro/openzro-operator/internal/util"
	openzro "github.com/openzro/openzro/management/client/rest"
	"github.com/openzro/openzro/management/server/http/api"
)

var _ = Describe("OZRoutingPeer Controller", func() {
	Context("When reconciling a resource", func() {
		const resourceName = "test-resource"

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: "default",
		}
		ozroutingpeer := &openzrov1.OZRoutingPeer{}
		var openzroClient *openzro.Client
		var mux *http.ServeMux
		var server *httptest.Server
		var controllerReconciler *OZRoutingPeerReconciler

		BeforeEach(func() {
			ctrl.SetLogger(logr.New(GinkgoLogr.GetSink()))
			mux = &http.ServeMux{}
			server = httptest.NewServer(mux)
			openzroClient = openzro.New(server.URL, "ABC")
			controllerReconciler = &OZRoutingPeerReconciler{
				Client:             k8sClient,
				OpenZro:            openzroClient,
				ClientImage:        "openzro/openzro:latest",
				ClusterName:        "kubernetes",
				DefaultLabels:      make(map[string]string),
				NamespacedNetworks: false,
			}

			// Default Accounts mock so handleAdmissionExempt
			// (called on every successful Reconcile) doesn't 404.
			// Tests that exercise admission-exempt behavior can
			// override this with mux.HandleFunc.
			mux.HandleFunc("/api/accounts", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode([]api.Account{{
					Id:       "test-account",
					Settings: api.AccountSettings{AdmissionExemptGroups: util.Ptr([]string{})},
				}})
			})
			mux.HandleFunc("/api/accounts/test-account", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(api.Account{Id: "test-account"})
			})

			By("creating the custom resource for the Kind OZRoutingPeer")
			err := k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)
			if err != nil && errors.IsNotFound(err) {
				ozroutingpeer = &openzrov1.OZRoutingPeer{
					ObjectMeta: metav1.ObjectMeta{
						Name:       resourceName,
						Namespace:  "default",
						Finalizers: []string{"openzro.io/cleanup"},
					},
					Spec: openzrov1.OZRoutingPeerSpec{
						Replicas: util.Ptr(int32(0)),
					},
				}
				Expect(k8sClient.Create(ctx, ozroutingpeer)).To(Succeed())
			}
		})

		AfterEach(func() {
			resource := &openzrov1.OZRoutingPeer{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())

				if len(resource.Finalizers) > 0 {
					resource.Finalizers = nil
					Expect(k8sClient.Update(ctx, resource)).To(Succeed())
				}

				err = k8sClient.Delete(ctx, resource)
				if !errors.IsNotFound(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			}

			group := &openzrov1.OZGroup{}
			err = k8sClient.Get(ctx, typeNamespacedName, group)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())

				if len(group.Finalizers) > 0 {
					group.Finalizers = nil
					Expect(k8sClient.Update(ctx, group)).To(Succeed())
				}

				err = k8sClient.Delete(ctx, group)
				if !errors.IsNotFound(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			}

			deploy := &appsv1.Deployment{}
			err = k8sClient.Get(ctx, typeNamespacedName, deploy)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())

				if len(deploy.Finalizers) > 0 {
					deploy.Finalizers = nil
					Expect(k8sClient.Update(ctx, deploy)).To(Succeed())
				}

				err = k8sClient.Delete(ctx, deploy)
				if !errors.IsNotFound(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			}

			secret := &corev1.Secret{}
			err = k8sClient.Get(ctx, typeNamespacedName, secret)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())

				if len(secret.Finalizers) > 0 {
					secret.Finalizers = nil
					Expect(k8sClient.Update(ctx, secret)).To(Succeed())
				}

				err = k8sClient.Delete(ctx, secret)
				if !errors.IsNotFound(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			}

			ozresource := &openzrov1.OZResource{}
			err = k8sClient.Get(ctx, typeNamespacedName, ozresource)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())

				if len(ozresource.Finalizers) > 0 {
					ozresource.Finalizers = nil
					Expect(k8sClient.Update(ctx, ozresource)).To(Succeed())
				}

				err = k8sClient.Delete(ctx, ozresource)
				if !errors.IsNotFound(err) {
					Expect(err).NotTo(HaveOccurred())
				}
			}
		})

		When("Network doesn't exist", func() {
			BeforeEach(func() {
				group := &openzrov1.OZGroup{
					ObjectMeta: metav1.ObjectMeta{
						Name:      typeNamespacedName.Name,
						Namespace: typeNamespacedName.Namespace,
					},
					Spec: openzrov1.OZGroupSpec{
						Name: controllerReconciler.ClusterName,
					},
				}
				Expect(k8sClient.Create(ctx, group)).To(Succeed())
			})
			It("should create network", func() {
				networkCreated := false
				mux.HandleFunc("/api/networks", func(w http.ResponseWriter, r *http.Request) {
					defer GinkgoRecover()
					switch r.Method {
					case http.MethodPost:
						networkCreated = true
						var req api.PostApiNetworksJSONRequestBody
						bs, err := io.ReadAll(r.Body)
						Expect(err).NotTo(HaveOccurred())
						Expect(json.Unmarshal(bs, &req)).To(Succeed())
						Expect(req.Name).To(Equal(controllerReconciler.ClusterName))
						Expect(req.Description).NotTo(BeNil())
						Expect(req.Description).To(BeEquivalentTo(&networkDescription))
						resp := api.Network{
							Id:          "test",
							Description: req.Description,
							Name:        req.Name,
						}
						bs, err = json.Marshal(resp)
						Expect(err).NotTo(HaveOccurred())
						_, err = w.Write(bs)
						Expect(err).NotTo(HaveOccurred())
					case http.MethodGet:
						_, err := w.Write([]byte("[]"))
						Expect(err).NotTo(HaveOccurred())
					}
				})
				_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: typeNamespacedName,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(networkCreated).To(BeTrue())

				Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
				Expect(ozroutingpeer.Status.NetworkID).NotTo(BeNil())
				Expect(*ozroutingpeer.Status.NetworkID).To(Equal("test"))
			})
		})
		When("Network exists", func() {
			BeforeEach(func() {
				mux.HandleFunc("/api/networks", func(w http.ResponseWriter, r *http.Request) {
					defer GinkgoRecover()
					if r.Method == http.MethodGet {
						resp := []api.Network{
							{
								Id:          "test",
								Description: &networkDescription,
								Name:        controllerReconciler.ClusterName,
							},
						}
						bs, err := json.Marshal(resp)
						Expect(err).NotTo(HaveOccurred())
						_, err = w.Write(bs)
						Expect(err).NotTo(HaveOccurred())
					}
				})

				ozroutingpeer.Status.NetworkID = util.Ptr("test")
				Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())
			})
			Describe("Network Router changes", func() {
				BeforeEach(func() {
					group := &openzrov1.OZGroup{
						ObjectMeta: metav1.ObjectMeta{
							Name:      typeNamespacedName.Name,
							Namespace: typeNamespacedName.Namespace,
						},
						Spec: openzrov1.OZGroupSpec{
							Name: controllerReconciler.ClusterName,
						},
					}
					Expect(k8sClient.Create(ctx, group)).To(Succeed())

					group.Status.GroupID = util.Ptr("test")
					Expect(k8sClient.Status().Update(ctx, group)).To(Succeed())

					ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
					Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

					mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
						defer GinkgoRecover()
						resp := api.SetupKey{
							Id:      "skid",
							Revoked: false,
						}
						bs, err := json.Marshal(resp)
						Expect(err).NotTo(HaveOccurred())
						_, err = w.Write(bs)
						Expect(err).NotTo(HaveOccurred())
					})

					secret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: typeNamespacedName.Namespace,
							Name:      typeNamespacedName.Name,
						},
						Data: map[string][]byte{
							"setupKey": []byte("SuperSecret"),
						},
					}
					Expect(k8sClient.Create(ctx, secret)).To(Succeed())
				})

				When("Network Router doesn't exist", func() {
					It("should create network router", func() {
						routerCreated := false
						mux.HandleFunc("/api/networks/test/routers", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							switch r.Method {
							case http.MethodPost:
								routerCreated = true
								var req api.PostApiNetworksNetworkIdRoutersJSONRequestBody
								bs, err := io.ReadAll(r.Body)
								Expect(err).NotTo(HaveOccurred())
								Expect(json.Unmarshal(bs, &req)).To(Succeed())
								Expect(req.Enabled).To(BeTrue())
								Expect(req.Masquerade).To(BeTrue())
								Expect(req.Metric).To(Equal(9999))
								Expect(req.PeerGroups).NotTo(BeNil())
								Expect(*req.PeerGroups).To(ConsistOf([]string{"test"}))

								resp := api.NetworkRouter{
									Id:         "test",
									Enabled:    true,
									Masquerade: true,
									Metric:     9999,
									PeerGroups: req.PeerGroups,
								}
								bs, err = json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							case http.MethodGet:
								resp := []api.NetworkRouter{}
								bs, err := json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							}
						})

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(routerCreated).To(BeTrue())

						Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
						Expect(ozroutingpeer.Status.RouterID).NotTo(BeNil())
						Expect(*ozroutingpeer.Status.RouterID).To(Equal("test"))
					})
				})
				When("Network Router is out-of-date", func() {
					It("should update network router", func() {
						ozroutingpeer.Status.RouterID = util.Ptr("test")
						Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

						routerUpdated := false
						mux.HandleFunc("/api/networks/test/routers", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							if r.Method == http.MethodGet {
								resp := []api.NetworkRouter{
									{
										Id:         "test",
										Enabled:    false,
										Masquerade: false,
										Metric:     0,
										PeerGroups: &[]string{},
									},
								}
								bs, err := json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							}
						})

						mux.HandleFunc("/api/networks/test/routers/test", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							if r.Method == http.MethodPut {
								routerUpdated = true
								var req api.PutApiNetworksNetworkIdRoutersRouterIdJSONRequestBody
								bs, err := io.ReadAll(r.Body)
								Expect(err).NotTo(HaveOccurred())
								Expect(json.Unmarshal(bs, &req)).To(Succeed())
								Expect(req.Enabled).To(BeTrue())
								Expect(req.Masquerade).To(BeTrue())
								Expect(req.Metric).To(Equal(9999))
								Expect(req.PeerGroups).NotTo(BeNil())
								Expect(*req.PeerGroups).To(ConsistOf([]string{"test"}))

								resp := api.NetworkRouter{
									Id:         "test",
									Enabled:    true,
									Masquerade: true,
									Metric:     9999,
									PeerGroups: req.PeerGroups,
								}
								bs, err = json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							}
						})

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(routerUpdated).To(BeTrue())

						Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
						Expect(ozroutingpeer.Status.RouterID).NotTo(BeNil())
						Expect(*ozroutingpeer.Status.RouterID).To(Equal("test"))
					})
				})
				// Regression tests for openzro-operator#53: several
				// OZRoutingPeers can share one network, so a peer must
				// only ever touch the router it owns.
				Describe("Network shared with another routing peer", func() {
					foreignRouter := func() api.NetworkRouter {
						return api.NetworkRouter{
							Id:         "foreign",
							Enabled:    true,
							Masquerade: true,
							Metric:     100,
							PeerGroups: &[]string{"other-group"},
						}
					}
					var routers []api.NetworkRouter
					var createdGroups []string
					BeforeEach(func() {
						routers = nil
						createdGroups = nil
						mux.HandleFunc("/api/networks/test/routers", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							switch r.Method {
							case http.MethodGet:
								writeJSONResponse(w, routers)
							case http.MethodPost:
								var req api.PostApiNetworksNetworkIdRoutersJSONRequestBody
								Expect(json.NewDecoder(r.Body).Decode(&req)).To(Succeed())
								createdGroups = append(createdGroups, *req.PeerGroups...)
								writeJSONResponse(w, api.NetworkRouter{
									Id:         "own",
									Enabled:    req.Enabled,
									Masquerade: req.Masquerade,
									Metric:     req.Metric,
									PeerGroups: req.PeerGroups,
								})
							default:
								Fail("unexpected " + r.Method + " on network routers")
							}
						})
						mux.HandleFunc("/api/networks/test/routers/foreign", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							Fail("must not touch another routing peer's router: " + r.Method)
						})
					})

					It("should create its own router instead of adopting another peer's", func() {
						routers = []api.NetworkRouter{foreignRouter()}

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(createdGroups).To(Equal([]string{"test"}))

						Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
						Expect(ozroutingpeer.Status.RouterID).To(Equal(util.Ptr("own")))
					})

					It("should adopt a router that already routes through its own group", func() {
						routers = []api.NetworkRouter{foreignRouter(), {
							Id:         "own",
							Enabled:    true,
							Masquerade: true,
							Metric:     9999,
							PeerGroups: &[]string{"test"},
						}}

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(createdGroups).To(BeEmpty())

						Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
						Expect(ozroutingpeer.Status.RouterID).To(Equal(util.Ptr("own")))
					})

					It("should reconcile the router in its status, not the first one listed", func() {
						ozroutingpeer.Status.RouterID = util.Ptr("own")
						Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())
						routers = []api.NetworkRouter{foreignRouter(), {
							Id:         "own",
							Enabled:    false,
							Masquerade: true,
							Metric:     9999,
							PeerGroups: &[]string{"test"},
						}}

						ownUpdated := false
						mux.HandleFunc("/api/networks/test/routers/own", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							Expect(r.Method).To(Equal(http.MethodPut))
							var req api.PutApiNetworksNetworkIdRoutersRouterIdJSONRequestBody
							Expect(json.NewDecoder(r.Body).Decode(&req)).To(Succeed())
							Expect(req.Enabled).To(BeTrue())
							Expect(*req.PeerGroups).To(Equal([]string{"test"}))
							ownUpdated = true
							writeJSONResponse(w, api.NetworkRouter{Id: "own", Enabled: true, PeerGroups: req.PeerGroups})
						})

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(ownUpdated).To(BeTrue())
						Expect(createdGroups).To(BeEmpty())
					})

					It("should recreate its router when the one in its status is gone", func() {
						ozroutingpeer.Status.RouterID = util.Ptr("deleted-outside")
						Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())
						routers = []api.NetworkRouter{foreignRouter()}

						_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(createdGroups).To(Equal([]string{"test"}))

						Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
						Expect(ozroutingpeer.Status.RouterID).To(Equal(util.Ptr("own")))
					})
				})
			})
			When("Network Router exists", func() {
				// networkRouters is what GET /api/networks/test/routers
				// returns; tests may append routers owned by other peers.
				var networkRouters []api.NetworkRouter
				BeforeEach(func() {
					ozroutingpeer.Status.RouterID = util.Ptr("test")
					Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

					networkRouters = []api.NetworkRouter{
						{
							Id:         "test",
							Enabled:    true,
							Masquerade: true,
							Metric:     9999,
							PeerGroups: &[]string{"test"},
						},
					}
					mux.HandleFunc("/api/networks/test/routers", func(w http.ResponseWriter, r *http.Request) {
						defer GinkgoRecover()
						if r.Method == http.MethodGet {
							bs, err := json.Marshal(networkRouters)
							Expect(err).NotTo(HaveOccurred())
							_, err = w.Write(bs)
							Expect(err).NotTo(HaveOccurred())
						}
					})
				})
				When("Group doesn't exist", func() {
					BeforeEach(func() {
						ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
						Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

						mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
							defer GinkgoRecover()
							resp := api.SetupKey{
								Id:      "skid",
								Revoked: false,
							}
							bs, err := json.Marshal(resp)
							Expect(err).NotTo(HaveOccurred())
							_, err = w.Write(bs)
							Expect(err).NotTo(HaveOccurred())
						})

						secret := &corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Namespace: typeNamespacedName.Namespace,
								Name:      typeNamespacedName.Name,
							},
							Data: map[string][]byte{
								"setupKey": []byte("SuperSecret"),
							},
						}
						Expect(k8sClient.Create(ctx, secret)).To(Succeed())
					})
					It("should create group and requeue to get its ID", func() {
						controllerReconciler.DefaultLabels = map[string]string{"dog": "bark"}
						res, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
						Expect(res.RequeueAfter).To(BeNumerically(">", 0))

						group := &openzrov1.OZGroup{}
						Expect(k8sClient.Get(ctx, typeNamespacedName, group)).To(Succeed())
						Expect(group.Spec.Name).To(Equal(controllerReconciler.ClusterName))
						Expect(group.Labels).To(HaveKeyWithValue("dog", "bark"))

						group.Status.GroupID = util.Ptr("test")
						Expect(k8sClient.Status().Update(ctx, group)).To(Succeed())

						_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
							NamespacedName: typeNamespacedName,
						})
						Expect(err).NotTo(HaveOccurred())
					})
				})
				When("Group exists", func() {
					BeforeEach(func() {
						group := &openzrov1.OZGroup{
							ObjectMeta: metav1.ObjectMeta{
								Name:       typeNamespacedName.Name,
								Namespace:  typeNamespacedName.Namespace,
								Finalizers: []string{"openzro.io/routing-peer-cleanup", "openzro.io/group-cleanup"},
							},
							Spec: openzrov1.OZGroupSpec{
								Name: controllerReconciler.ClusterName,
							},
						}
						Expect(k8sClient.Create(ctx, group)).To(Succeed())

						group.Status.GroupID = util.Ptr("test")
						Expect(k8sClient.Status().Update(ctx, group)).To(Succeed())
					})

					Describe("Setup Key Behavior", func() {
						When("Setup key doesn't exist", func() {
							It("should create setup key and save it in Secret", func() {
								setupKeyCreated := false
								mux.HandleFunc("/api/setup-keys", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									if r.Method == http.MethodPost {
										setupKeyCreated = true
										var req api.PostApiSetupKeysJSONRequestBody
										bs, err := io.ReadAll(r.Body)
										Expect(err).NotTo(HaveOccurred())
										Expect(json.Unmarshal(bs, &req)).To(Succeed())
										Expect(req.AutoGroups).To(ConsistOf([]string{"test"}))
										Expect(req.Ephemeral).To(BeEquivalentTo(util.Ptr(false)))
										Expect(req.ExpiresIn).To(BeZero())
										Expect(req.Name).To(Equal(controllerReconciler.ClusterName))
										Expect(req.Type).To(Equal("reusable"))
										Expect(req.UsageLimit).To(BeZero())
										resp := api.SetupKeyClear{
											AutoGroups: req.AutoGroups,
											Ephemeral:  *req.Ephemeral,
											Id:         "test",
											Key:        "SuperSecretKey",
											Name:       req.Name,
											Valid:      true,
										}
										bs, err = json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									}
								})
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(setupKeyCreated).To(BeTrue())

								secret := &corev1.Secret{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, secret)).To(Succeed())
								Expect(secret.Data).To(HaveKey("setupKey"))
								Expect(secret.Data["setupKey"]).To(BeEquivalentTo([]byte("SuperSecretKey")))
							})
						})
						When("Setup key exists but secret is invalid", func() {
							It("should delete old setup key and requeue to regenerate", func() {
								setupKeyCreated := false
								mux.HandleFunc("/api/setup-keys", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									if r.Method == http.MethodPost {
										setupKeyCreated = true
										var req api.PostApiSetupKeysJSONRequestBody
										bs, err := io.ReadAll(r.Body)
										Expect(err).NotTo(HaveOccurred())
										Expect(json.Unmarshal(bs, &req)).To(Succeed())
										Expect(req.AutoGroups).To(ConsistOf([]string{"test"}))
										Expect(req.Ephemeral).To(BeEquivalentTo(util.Ptr(false)))
										Expect(req.ExpiresIn).To(BeZero())
										Expect(req.Name).To(Equal(controllerReconciler.ClusterName))
										Expect(req.Type).To(Equal("reusable"))
										Expect(req.UsageLimit).To(BeZero())
										resp := api.SetupKeyClear{
											AutoGroups: req.AutoGroups,
											Ephemeral:  *req.Ephemeral,
											Id:         "test",
											Key:        "SuperSecretKey",
											Name:       req.Name,
											Valid:      true,
										}
										bs, err = json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									}
								})

								setupKeyDeleted := false
								mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									switch r.Method {
									case http.MethodGet:
										resp := api.SetupKey{
											Id:      "skid",
											Revoked: false,
										}
										bs, err := json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									case http.MethodDelete:
										setupKeyDeleted = true
										_, err := w.Write([]byte(`{}`))
										Expect(err).NotTo(HaveOccurred())
									}
								})

								ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
								Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

								res, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(res.Requeue).To(BeTrue())
								Expect(setupKeyDeleted).To(BeTrue())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(setupKeyCreated).To(BeTrue())

								secret := &corev1.Secret{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, secret)).To(Succeed())
								Expect(secret.Data).To(HaveKey("setupKey"))
								Expect(secret.Data["setupKey"]).To(BeEquivalentTo([]byte("SuperSecretKey")))
							})
						})
						When("Setup key is revoked", func() {
							It("should delete setup key and requeue to recreate", func() {
								setupKeyCreated := false
								mux.HandleFunc("/api/setup-keys", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									if r.Method == http.MethodPost {
										setupKeyCreated = true
										var req api.PostApiSetupKeysJSONRequestBody
										bs, err := io.ReadAll(r.Body)
										Expect(err).NotTo(HaveOccurred())
										Expect(json.Unmarshal(bs, &req)).To(Succeed())
										Expect(req.AutoGroups).To(ConsistOf([]string{"test"}))
										Expect(req.Ephemeral).To(BeEquivalentTo(util.Ptr(false)))
										Expect(req.ExpiresIn).To(BeZero())
										Expect(req.Name).To(Equal(controllerReconciler.ClusterName))
										Expect(req.Type).To(Equal("reusable"))
										Expect(req.UsageLimit).To(BeZero())
										resp := api.SetupKeyClear{
											AutoGroups: req.AutoGroups,
											Ephemeral:  *req.Ephemeral,
											Id:         "test",
											Key:        "SuperSecretKey",
											Name:       req.Name,
											Valid:      true,
										}
										bs, err = json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									}
								})

								setupKeyDeleted := false
								mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									switch r.Method {
									case http.MethodGet:
										resp := api.SetupKey{
											Id:      "skid",
											Revoked: true,
										}
										bs, err := json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									case http.MethodDelete:
										setupKeyDeleted = true
										_, err := w.Write([]byte(`{}`))
										Expect(err).NotTo(HaveOccurred())
									}
								})

								ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
								Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

								secret := &corev1.Secret{
									ObjectMeta: metav1.ObjectMeta{
										Namespace: typeNamespacedName.Namespace,
										Name:      typeNamespacedName.Name,
									},
									StringData: map[string]string{
										"setupKey": "GoneKey",
									},
								}
								Expect(k8sClient.Create(ctx, secret)).To(Succeed())

								res, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(res.Requeue).To(BeTrue())
								Expect(setupKeyDeleted).To(BeTrue())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(setupKeyCreated).To(BeTrue())

								secret = &corev1.Secret{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, secret)).To(Succeed())
								Expect(secret.Data).To(HaveKey("setupKey"))
								Expect(secret.Data["setupKey"]).To(BeEquivalentTo([]byte("SuperSecretKey")))
							})
						})
						When("Setup key is deleted", func() {
							It("should requeue to recreate", func() {
								setupKeyCreated := false
								mux.HandleFunc("/api/setup-keys", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									if r.Method == http.MethodPost {
										setupKeyCreated = true
										var req api.PostApiSetupKeysJSONRequestBody
										bs, err := io.ReadAll(r.Body)
										Expect(err).NotTo(HaveOccurred())
										Expect(json.Unmarshal(bs, &req)).To(Succeed())
										Expect(req.AutoGroups).To(ConsistOf([]string{"test"}))
										Expect(req.Ephemeral).To(BeEquivalentTo(util.Ptr(false)))
										Expect(req.ExpiresIn).To(BeZero())
										Expect(req.Name).To(Equal(controllerReconciler.ClusterName))
										Expect(req.Type).To(Equal("reusable"))
										Expect(req.UsageLimit).To(BeZero())
										resp := api.SetupKeyClear{
											AutoGroups: req.AutoGroups,
											Ephemeral:  *req.Ephemeral,
											Id:         "test",
											Key:        "SuperSecretKey",
											Name:       req.Name,
											Valid:      true,
										}
										bs, err = json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									}
								})

								setupKeyDeleted := false
								mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									switch r.Method {
									case http.MethodGet:
										w.WriteHeader(404)
										_, err := w.Write([]byte(`{"message": "setup-key skid not found", "code": 404}`))
										Expect(err).NotTo(HaveOccurred())
									case http.MethodDelete:
										setupKeyDeleted = true
										_, err := w.Write([]byte(`{}`))
										Expect(err).NotTo(HaveOccurred())
									}
								})

								ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
								Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

								secret := &corev1.Secret{
									ObjectMeta: metav1.ObjectMeta{
										Namespace: typeNamespacedName.Namespace,
										Name:      typeNamespacedName.Name,
									},
									StringData: map[string]string{
										"setupKey": "GoneKey",
									},
								}
								Expect(k8sClient.Create(ctx, secret)).To(Succeed())

								res, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(res.Requeue).To(BeTrue())
								Expect(setupKeyDeleted).To(BeFalse())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(setupKeyCreated).To(BeTrue())

								secret = &corev1.Secret{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, secret)).To(Succeed())
								Expect(secret.Data).To(HaveKey("setupKey"))
								Expect(secret.Data["setupKey"]).To(BeEquivalentTo([]byte("SuperSecretKey")))
							})
						})
						When("Setup key exists and is valid", func() {
							It("should do nothing", func() {
								setupKeyDeleted := false
								mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									switch r.Method {
									case http.MethodGet:
										resp := api.SetupKey{
											Id:      "skid",
											Revoked: false,
										}
										bs, err := json.Marshal(resp)
										Expect(err).NotTo(HaveOccurred())
										_, err = w.Write(bs)
										Expect(err).NotTo(HaveOccurred())
									case http.MethodDelete:
										setupKeyDeleted = true
										_, err := w.Write([]byte(`{}`))
										Expect(err).NotTo(HaveOccurred())
									}
								})

								ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
								Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

								secret := &corev1.Secret{
									ObjectMeta: metav1.ObjectMeta{
										Namespace: typeNamespacedName.Namespace,
										Name:      typeNamespacedName.Name,
									},
									StringData: map[string]string{
										"setupKey": "OriginalKey",
									},
								}
								Expect(k8sClient.Create(ctx, secret)).To(Succeed())

								res, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(res.Requeue).To(BeFalse())
								Expect(setupKeyDeleted).To(BeFalse())

								secret = &corev1.Secret{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, secret)).To(Succeed())
								Expect(secret.Data).To(HaveKey("setupKey"))
								Expect(secret.Data["setupKey"]).To(BeEquivalentTo([]byte("OriginalKey")))
							})
						})
					})
					Describe("Deployment Behavior", func() {
						BeforeEach(func() {
							ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
							Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

							mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
								defer GinkgoRecover()
								resp := api.SetupKey{
									Id:      "skid",
									Revoked: false,
								}
								bs, err := json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							})

							secret := &corev1.Secret{
								ObjectMeta: metav1.ObjectMeta{
									Namespace: typeNamespacedName.Namespace,
									Name:      typeNamespacedName.Name,
								},
								Data: map[string][]byte{
									"setupKey": []byte("SuperSecret"),
								},
							}
							Expect(k8sClient.Create(ctx, secret)).To(Succeed())
						})

						When("Deployment doesn't exist", func() {
							It("should create deployment", func() {
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.OwnerReferences).To(HaveLen(1))
								Expect(deployment.Spec.Replicas).To(BeEquivalentTo(util.Ptr(int32(0))))
								Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))
								Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal(controllerReconciler.ClientImage))
							})
						})

						When("Default labels exist", func() {
							It("should add labels to Deployment and Pod metadata", func() {
								controllerReconciler.DefaultLabels = map[string]string{
									"cat": "meow",
									"dog": "bark",
								}
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.Labels).To(HaveKeyWithValue("cat", "meow"))
								Expect(deployment.Labels).To(HaveKeyWithValue("dog", "bark"))
							})
						})

						When("Deployment is out-of-date", func() {
							It("should update deployment", func() {
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								deployment.Spec.Replicas = util.Ptr(int32(15))
								Expect(k8sClient.Update(ctx, deployment)).To(Succeed())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								deployment = &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.Spec.Replicas).To(BeEquivalentTo(util.Ptr(int32(0))))
							})
						})
						When("Deployment is up-to-date", func() {
							It("should ", func() {
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								resourceVersion := deployment.ResourceVersion

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								deployment = &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.ResourceVersion).To(Equal(resourceVersion))
							})
						})

						When("Privileged mode is enabled", func() {
							It("should create deployment with privileged security context", func() {
								Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
								ozroutingpeer.Spec.Privileged = util.Ptr(true)
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))

								container := deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext).NotTo(BeNil())
								Expect(container.SecurityContext.Privileged).NotTo(BeNil())
								Expect(*container.SecurityContext.Privileged).To(BeTrue())
								Expect(container.SecurityContext.Capabilities).NotTo(BeNil())
								Expect(container.SecurityContext.Capabilities.Add).To(ContainElement(corev1.Capability("NET_ADMIN")))
							})
						})

						When("Privileged mode is disabled", func() {
							It("should create deployment with non-privileged security context", func() {
								Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
								ozroutingpeer.Spec.Privileged = util.Ptr(false)
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))

								container := deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext).NotTo(BeNil())
								Expect(container.SecurityContext.Privileged).To(BeNil())
								Expect(container.SecurityContext.Capabilities).NotTo(BeNil())
								Expect(container.SecurityContext.Capabilities.Add).To(ContainElement(corev1.Capability("NET_ADMIN")))
							})
						})

						When("Privileged mode is not specified", func() {
							It("should create deployment with default security context (non-privileged)", func() {
								// Ensure Privileged is nil (default)
								Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
								ozroutingpeer.Spec.Privileged = nil
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))

								container := deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext).NotTo(BeNil())
								Expect(container.SecurityContext.Privileged).To(BeNil())
								Expect(container.SecurityContext.Capabilities).NotTo(BeNil())
								Expect(container.SecurityContext.Capabilities.Add).To(ContainElement(corev1.Capability("NET_ADMIN")))
							})
						})

						When("Deployment exists and privileged mode changes", func() {
							It("should update deployment security context when privileged mode is enabled", func() {
								// First create deployment without privileged mode
								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								// Verify initial state
								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								container := deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext.Privileged).To(BeNil())

								// Enable privileged mode
								Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
								ozroutingpeer.Spec.Privileged = util.Ptr(true)
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								// Verify privileged mode is now enabled
								deployment = &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								container = deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext.Privileged).NotTo(BeNil())
								Expect(*container.SecurityContext.Privileged).To(BeTrue())
							})

							It("should update deployment security context when privileged mode is disabled", func() {
								// First create deployment with privileged mode enabled
								ozroutingpeer.Spec.Privileged = util.Ptr(true)
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								// Verify initial privileged state
								deployment := &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								container := deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext.Privileged).NotTo(BeNil())
								Expect(*container.SecurityContext.Privileged).To(BeTrue())

								// Disable privileged mode
								Expect(k8sClient.Get(ctx, typeNamespacedName, ozroutingpeer)).To(Succeed())
								ozroutingpeer.Spec.Privileged = util.Ptr(false)
								Expect(k8sClient.Update(ctx, ozroutingpeer)).To(Succeed())

								_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())

								// Verify privileged mode is now disabled
								deployment = &appsv1.Deployment{}
								Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
								container = deployment.Spec.Template.Spec.Containers[0]
								Expect(container.SecurityContext.Privileged).To(BeNil())
							})
						})
					})
					When("OZRoutingPeer is set for deletion", func() {
						networkDeleted := false
						routerDeleted := false
						// apiResources is what GET /api/networks/test/resources
						// returns: resources the management API still holds.
						var apiResources []api.NetworkResource
						BeforeEach(func() {
							networkDeleted = false
							routerDeleted = false
							apiResources = nil
							mux.HandleFunc("/api/networks/test/routers/test", func(w http.ResponseWriter, r *http.Request) {
								defer GinkgoRecover()
								Expect(r.Method).To(Equal(http.MethodDelete))
								routerDeleted = true
								_, err := w.Write([]byte(`{}`))
								Expect(err).NotTo(HaveOccurred())
							})
							mux.HandleFunc("/api/networks/test/resources", func(w http.ResponseWriter, r *http.Request) {
								defer GinkgoRecover()
								Expect(r.Method).To(Equal(http.MethodGet))
								writeJSONResponse(w, apiResources)
							})
							ozroutingpeer.Status.SetupKeyID = util.Ptr("skid")
							Expect(k8sClient.Status().Update(ctx, ozroutingpeer)).To(Succeed())

							mux.HandleFunc("/api/setup-keys/skid", func(w http.ResponseWriter, r *http.Request) {
								defer GinkgoRecover()
								resp := api.SetupKey{
									Id:      "skid",
									Revoked: false,
								}
								bs, err := json.Marshal(resp)
								Expect(err).NotTo(HaveOccurred())
								_, err = w.Write(bs)
								Expect(err).NotTo(HaveOccurred())
							})

							secret := &corev1.Secret{
								ObjectMeta: metav1.ObjectMeta{
									Namespace: typeNamespacedName.Namespace,
									Name:      typeNamespacedName.Name,
								},
								Data: map[string][]byte{
									"setupKey": []byte("SuperSecret"),
								},
							}
							Expect(k8sClient.Create(ctx, secret)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())

							mux.HandleFunc("/api/networks/test", func(w http.ResponseWriter, r *http.Request) {
								defer GinkgoRecover()
								Expect(r.Method).To(Equal(http.MethodDelete))
								_, err = w.Write([]byte(`{}`))
								Expect(err).NotTo(HaveOccurred())
								networkDeleted = true
							})
						})

						It("should remove finalizer from OZGroup", func() {
							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							group := &openzrov1.OZGroup{}
							Expect(k8sClient.Get(ctx, typeNamespacedName, group)).To(Succeed())
							Expect(group.Finalizers).NotTo(ContainElement("openzro.io/routing-peer-cleanup"))
						})

						It("should delete Network Router", func() {
							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							Expect(networkDeleted).To(BeTrue())
						})

						It("should delete Network", func() {
							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							Expect(networkDeleted).To(BeTrue())
						})

						It("should delete deployment", func() {
							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							deployment := &appsv1.Deployment{}
							err = k8sClient.Get(ctx, typeNamespacedName, deployment)
							Expect(errors.IsNotFound(err)).To(BeTrue())
						})

						It("should delete any hanging OZResources", func() {
							nbResource := &openzrov1.OZResource{
								ObjectMeta: metav1.ObjectMeta{
									Name:      typeNamespacedName.Name,
									Namespace: typeNamespacedName.Namespace,
								},
								Spec: openzrov1.OZResourceSpec{
									Name:      "test",
									NetworkID: *ozroutingpeer.Status.NetworkID,
									Address:   "test",
									Groups:    []string{"grp"},
								},
							}
							Expect(k8sClient.Create(ctx, nbResource)).To(Succeed())
							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							nbResource = &openzrov1.OZResource{}
							err = k8sClient.Get(ctx, typeNamespacedName, nbResource)
							Expect(errors.IsNotFound(err)).To(BeTrue())
						})

						// Regression tests for openzro-operator#53.
						When("another routing peer still routes the network", func() {
							BeforeEach(func() {
								networkRouters = append(networkRouters, api.NetworkRouter{
									Id:         "foreign",
									Enabled:    true,
									Masquerade: true,
									Metric:     100,
									PeerGroups: &[]string{"other-group"},
								})
								mux.HandleFunc("/api/networks/test/routers/foreign", func(w http.ResponseWriter, r *http.Request) {
									defer GinkgoRecover()
									Fail("must not touch another routing peer's router: " + r.Method)
								})
							})

							It("should delete only its own router and keep the network and its OZResources", func() {
								nbResource := &openzrov1.OZResource{
									ObjectMeta: metav1.ObjectMeta{
										Name:      typeNamespacedName.Name,
										Namespace: typeNamespacedName.Namespace,
									},
									Spec: openzrov1.OZResourceSpec{
										Name:      "test",
										NetworkID: *ozroutingpeer.Status.NetworkID,
										Address:   "test",
										Groups:    []string{"grp"},
									},
								}
								Expect(k8sClient.Create(ctx, nbResource)).To(Succeed())
								DeferCleanup(func() {
									Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, nbResource))).To(Succeed())
								})

								Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
								result, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
									NamespacedName: typeNamespacedName,
								})
								Expect(err).NotTo(HaveOccurred())
								Expect(result.RequeueAfter).To(BeZero())
								Expect(routerDeleted).To(BeTrue())
								Expect(networkDeleted).To(BeFalse())
								Expect(k8sClient.Get(ctx, typeNamespacedName, &openzrov1.OZResource{})).To(Succeed())
							})
						})

						It("should keep a network that still holds resources it does not manage", func() {
							apiResources = []api.NetworkResource{{Id: "added-in-dashboard"}}

							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							result, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							Expect(result.RequeueAfter).To(BeZero())
							Expect(networkDeleted).To(BeFalse())
							Expect(routerDeleted).To(BeTrue())
						})

						It("should delete the network even when OZResources exist for other networks", func() {
							otherResource := &openzrov1.OZResource{
								ObjectMeta: metav1.ObjectMeta{
									Name:      "other-network-resource",
									Namespace: typeNamespacedName.Namespace,
								},
								Spec: openzrov1.OZResourceSpec{
									Name:      "other",
									NetworkID: "other-network",
									Address:   "other",
									Groups:    []string{"grp"},
								},
							}
							Expect(k8sClient.Create(ctx, otherResource)).To(Succeed())
							DeferCleanup(func() {
								Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, otherResource))).To(Succeed())
							})

							Expect(k8sClient.Delete(ctx, ozroutingpeer)).To(Succeed())
							_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
								NamespacedName: typeNamespacedName,
							})
							Expect(err).NotTo(HaveOccurred())
							Expect(networkDeleted).To(BeTrue())
							Expect(k8sClient.Get(ctx, types.NamespacedName{
								Name: otherResource.Name, Namespace: otherResource.Namespace,
							}, &openzrov1.OZResource{})).To(Succeed())
						})
					})
				})
			})
		})
	})
})

// writeJSONResponse encodes v as the body of a mocked management API response.
func writeJSONResponse(w http.ResponseWriter, v any) {
	bs, err := json.Marshal(v)
	Expect(err).NotTo(HaveOccurred())
	_, err = w.Write(bs)
	Expect(err).NotTo(HaveOccurred())
}
